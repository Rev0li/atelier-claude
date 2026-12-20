package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Filmer une prise depuis l'étape Tournage. Un seul ffmpeg ouvre la webcam et le
// micro ; il envoie une petite copie de l'image en UDP à mpv, qui sert d'aperçu.
// En UDP, fermer l'aperçu ou le voir ralentir ne touche jamais l'enregistrement.

const (
	compteARebours = 3 * time.Second
	classeApercu   = "claude-record-apercu"
)

type phaseFilm int

const (
	cadrage     phaseFilm = iota // aperçu et réglages, rien n'est enregistré
	transition                   // la caméra s'ouvre ou se ferme
	enregistrer                  // compte à rebours compris
)

// Reglages de tournage, gardés d'une fois sur l'autre.
type Reglages struct {
	Micro    string `json:"micro"`
	Rotation int    `json:"rotation"` // 0, 90 (horaire) ou 270 : webcam posée sur le côté
	Cacher   bool   `json:"cacher"`   // masquer l'aperçu pendant la prise

	Whisper       string `json:"whisper,omitempty"`        // whisper-server ; vide : cherché tout seul
	ModeleWhisper string `json:"modele_whisper,omitempty"` // fichier ggml-*.bin
	Chrome        string `json:"chrome,omitempty"`         // Chromium des animations ; vide : cherché
	Sons          string `json:"sons,omitempty"`           // bibliothèque de musiques et bruitages ; vide : ~/Videos/montage/sons
}

func cheminReglages() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = filepath.Join(maison(), ".config")
	}
	return filepath.Join(d, "claude-record.json")
}

func lireReglages() (r Reglages) {
	if brut, err := os.ReadFile(cheminReglages()); err == nil {
		_ = json.Unmarshal(brut, &r)
	}
	return r
}

func (r Reglages) sauver() {
	brut, _ := json.MarshalIndent(r, "", "  ")
	_ = os.MkdirAll(filepath.Dir(cheminReglages()), 0o755)
	_ = ecrire(cheminReglages(), brut)
}

// ---- matériel --------------------------------------------------------------

type Micro struct {
	Nom    string
	Libel  string
	Volume int // en pourcentage
}

func micros() []Micro {
	brut, err := exec.Command("pactl", "-f", "json", "list", "sources").Output()
	var l []struct {
		Name, Description string
		ActivePort        string `json:"active_port"`
		Volume            map[string]struct {
			Pourcent string `json:"value_percent"`
		}
	}
	if err != nil || json.Unmarshal(brut, &l) != nil {
		return nil
	}
	var res []Micro
	for _, s := range l {
		if strings.HasSuffix(s.Name, ".monitor") {
			continue // c'est ce que jouent les haut-parleurs, pas un micro
		}
		m := Micro{Nom: s.Name, Libel: s.Description}
		switch {
		case strings.Contains(s.ActivePort, "rear-mic"):
			m.Libel = "Prise micro arrière du PC"
		case strings.Contains(s.ActivePort, "front-mic"), strings.Contains(s.ActivePort, "headset"):
			m.Libel = "Prise micro avant du PC"
		}
		for _, v := range s.Volume {
			m.Volume, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(v.Pourcent), "%"))
		}
		res = append(res, m)
	}
	return res
}

func microParDefaut() string {
	brut, _ := exec.Command("pactl", "get-default-source").Output()
	return strings.TrimSpace(string(brut))
}

// camera rend la première webcam : /dev/videoN et son nom.
func camera() (string, string) {
	l, _ := filepath.Glob("/sys/class/video4linux/video*")
	for _, d := range l {
		if i, err := os.ReadFile(filepath.Join(d, "index")); err != nil || strings.TrimSpace(string(i)) != "0" {
			continue // index 1 et plus : métadonnées de la même caméra
		}
		nom, _ := os.ReadFile(filepath.Join(d, "name"))
		return "/dev/" + filepath.Base(d), strings.TrimSpace(string(nom))
	}
	return "", ""
}

// ---- un ffmpeg en cours ----------------------------------------------------

type captation struct {
	cmd     *exec.Cmd
	niveau  atomic.Uint64 // crête du dernier instant, en dB (bits d'un float64)
	debut   atomic.Int64  // premier son reçu, en nanosecondes ; 0 avant
	fini    chan struct{}
	erreurs bytes.Buffer // à lire seulement après fini
}

func (c *captation) db() float64 { return math.Float64frombits(c.niveau.Load()) }

func (c *captation) ecoule() time.Duration {
	if d := c.debut.Load(); d != 0 {
		return time.Since(time.Unix(0, d))
	}
	return 0
}

func (c *captation) terminee() bool {
	select {
	case <-c.fini:
		return true
	default:
		return false
	}
}

// arreter laisse ffmpeg finir son fichier, puis le force s'il ne répond plus.
func (c *captation) arreter() {
	if c == nil || c.terminee() {
		return
	}
	_ = c.cmd.Process.Signal(syscall.SIGINT)
	select {
	case <-c.fini:
	case <-time.After(6 * time.Second):
		_ = c.cmd.Process.Kill()
		<-c.fini
	}
}

var ligneNiveau = regexp.MustCompile(`Peak_level=(\S+)`)

// argumentsFfmpeg : fichier vide = cadrage seul ; cam vide = son seul.
func argumentsFfmpeg(cam, micro, fichier string, rotation, port int) []string {
	a := []string{"-hide_banner", "-v", "error", "-nostdin", "-y"}
	son := "[0:a]"
	var filtres []string
	if cam != "" {
		// Les deux entrées sont datées par l'horloge du PC, puis -isync recale le son
		// sur l'image : sinon l'écart d'ouverture des appareils désynchronise les lèvres.
		a = append(a, "-thread_queue_size", "512", "-f", "v4l2", "-ts", "abs", "-input_format", "mjpeg",
			"-video_size", "1920x1080", "-framerate", "30", "-i", cam, "-isync", "0")
		son = "[1:a]"
		redresse := map[int]string{90: "transpose=1,", 270: "transpose=2,"}[rotation]
		sortie := "[0:v]" + redresse + "format=yuv420p"
		if fichier != "" {
			filtres = append(filtres, sortie+",split[film][vue]")
		} else {
			filtres = append(filtres, sortie+"[vue]")
		}
		// L'aperçu montre le cadre vertical qui restera au montage, en miroir.
		filtres = append(filtres, "[vue]crop='min(iw,ih*9/16)':ih,scale=450:800,hflip[apercu]")
	}
	filtres = append(filtres, son+`astats=metadata=1:reset=1,ametadata=mode=print:key=lavfi.astats.Overall.Peak_level:file=pipe\\:1:direct=1[son]`)
	a = append(a, "-thread_queue_size", "1024", "-f", "pulse", "-fragment_size", "9600", "-i", micro,
		"-filter_complex", strings.Join(filtres, ";"))
	switch {
	case fichier == "":
		a = append(a, "-map", "[son]", "-f", "null", "/dev/null")
	case cam == "":
		a = append(a, "-map", "[son]", "-c:a", "pcm_s16le", fichier)
	default:
		a = append(a, "-map", "[film]", "-map", "[son]", "-r", "30", "-c:v", "libx264", "-preset", "veryfast", "-crf", "18",
			"-c:a", "aac", "-b:a", "192k", fichier)
	}
	if cam != "" {
		a = append(a, "-map", "[apercu]", "-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-g", "15",
			"-f", "mpegts", fmt.Sprintf("udp://127.0.0.1:%d?pkt_size=1316", port))
	}
	return a
}

func lancerCaptation(args []string) (*captation, error) {
	c := &captation{cmd: exec.Command("ffmpeg", args...), fini: make(chan struct{})}
	c.niveau.Store(math.Float64bits(math.Inf(-1)))
	// Groupe à part : un ctrl+c dans le terminal ne doit pas couper ffmpeg avant nous.
	// Et si claude-record meurt, ffmpeg s'arrête aussi : jamais de caméra oubliée.
	c.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGINT}
	c.cmd.Stderr = &c.erreurs
	sortie, err := c.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		s := bufio.NewScanner(sortie)
		for s.Scan() {
			m := ligneNiveau.FindStringSubmatch(s.Text())
			if m == nil {
				continue
			}
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				c.debut.CompareAndSwap(0, time.Now().UnixNano())
				c.niveau.Store(math.Float64bits(v))
			}
		}
		_ = c.cmd.Wait()
		close(c.fini)
	}()
	return c, nil
}

// imagesConstantes demande à la webcam de garder 30 images/s même s'il fait sombre
// (par défaut elle ralentit pour éclaircir). Sans effet si elle ne sait pas faire.
func imagesConstantes(cam string) {
	f, err := os.OpenFile(cam, os.O_RDWR, 0)
	if err != nil {
		return
	}
	defer f.Close()
	reglage := [2]uint32{0x009a0903, 0}     // V4L2_CID_EXPOSURE_AUTO_PRIORITY = 0
	_ = ioctl(f.Fd(), 0xc008561c, &reglage) // VIDIOC_S_CTRL
}

// ---- aperçu ----------------------------------------------------------------

func portLibre() int {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		return 23917
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

// ouvrirApercu lance mpv puis rend le clavier au terminal.
func ouvrirApercu(port int) *exec.Cmd {
	var active struct{ Address string }
	brut, _ := exec.Command("hyprctl", "activewindow", "-j").Output()
	_ = json.Unmarshal(brut, &active)
	cmd := exec.Command("mpv", "--no-config", "--profile=low-latency", "--untimed", "--no-audio", "--no-osc",
		"--osd-level=0", "--really-quiet", "--no-terminal", "--force-window=immediate", "--wayland-app-id="+classeApercu,
		"--title=Aperçu claude-record", "--autofit=450x800", fmt.Sprintf("udp://127.0.0.1:%d", port))
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if cmd.Start() != nil {
		return nil
	}
	go func() { _ = cmd.Wait() }()
	if active.Address != "" {
		go func() {
			for range 30 {
				time.Sleep(100 * time.Millisecond)
				l, _ := exec.Command("hyprctl", "clients", "-j").Output()
				if bytes.Contains(l, []byte(classeApercu)) {
					// Hyprland récent (Lua), sinon l'ancienne écriture.
					out, _ := exec.Command("hyprctl", "dispatch", fmt.Sprintf(`hl.dsp.focus({ window = "address:%s" })`, active.Address)).Output()
					if strings.TrimSpace(string(out)) != "ok" {
						_ = exec.Command("hyprctl", "dispatch", "focuswindow", "address:"+active.Address).Run()
					}
					return
				}
			}
		}()
	}
	return cmd
}

func fermerApercu(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}
}

// ---- tournage d'une prise --------------------------------------------------

type tournage struct {
	ep       *Episode
	prise    Prise
	cam      string // vide pour une voix off sans webcam
	camNom   string
	micros   []Micro
	micro    int
	reglages Reglages
	phase    phaseFilm
	capt     *captation
	apercu   *exec.Cmd
	port     int
	crete    float64 // maximum récent, redescend doucement
	sature   time.Time
	aRanger  bool // une prise est en cours ou vient de finir
	range_   sync.Mutex
}

// voixOff : une prise dont le nom contient « voix ». Elle est filmée aussi, pour
// les plans de coupe, mais le son suffit si la webcam manque.
func voixOff(p Prise) bool { return strings.Contains(strings.ToLower(p.Nom), "voix") }

func nouveauTournage(e *Episode, p Prise) (*tournage, error) {
	if p.Nom == "" || filepath.Base(p.Nom) != p.Nom || strings.HasPrefix(p.Nom, ".") {
		return nil, fmt.Errorf("nom de prise inutilisable : %q", p.Nom)
	}
	f := &tournage{ep: e, prise: p, micros: micros(), reglages: lireReglages(), port: portLibre(), crete: math.Inf(-1), phase: transition}
	if len(f.micros) == 0 {
		return nil, fmt.Errorf("aucun micro trouvé")
	}
	if f.cam, f.camNom = camera(); f.cam == "" && !voixOff(p) {
		return nil, fmt.Errorf("webcam introuvable : vérifie son câble USB")
	}
	voulu := f.reglages.Micro
	for range 2 {
		for i, m := range f.micros {
			if m.Nom == voulu {
				f.micro = i
				return f, nil
			}
		}
		voulu = microParDefaut() // le micro préféré n'est pas branché
	}
	return f, nil
}

func (f *tournage) extension() string {
	if f.cam == "" {
		return ".wav"
	}
	return ".mkv" // reste lisible même si l'enregistrement est coupé net
}

func (f *tournage) provisoire() string {
	return filepath.Join(f.ep.Dossier, "prises", "."+f.prise.Nom+f.extension())
}

// relancer ferme la captation en cours et en ouvre une autre (les appareils ne
// s'ouvrent qu'une fois). À appeler hors de la boucle d'affichage.
func relancer(ancienne *captation, cam string, args []string) (*captation, error) {
	ancienne.arreter()
	if cam != "" {
		imagesConstantes(cam)
	}
	return lancerCaptation(args)
}

func (f *tournage) arguments(enregistre bool) []string {
	fichier := ""
	if enregistre {
		fichier = f.provisoire()
	}
	return argumentsFfmpeg(f.cam, f.micros[f.micro].Nom, fichier, f.reglages.Rotation, f.port)
}

// ranger donne son nom à la prise. La précédente va dans prises/anciennes/.
func (f *tournage) ranger() (string, error) {
	f.range_.Lock() // la fin de prise et la fermeture du programme peuvent se croiser
	defer f.range_.Unlock()
	s, err := os.Stat(f.provisoire())
	if err != nil || s.Size() < 1000 {
		return "", fmt.Errorf("rien n'a été enregistré")
	}
	dossier := filepath.Join(f.ep.Dossier, "prises")
	for {
		ancienne := f.ep.prisePrete(f.prise)
		if ancienne == "" {
			break
		}
		rebut := filepath.Join(dossier, "anciennes")
		if err := os.MkdirAll(rebut, 0o755); err != nil {
			return "", err
		}
		nom := time.Now().Format("0102-150405.000") + "-" + ancienne
		if err := os.Rename(filepath.Join(dossier, ancienne), filepath.Join(rebut, nom)); err != nil {
			return "", err
		}
	}
	nom := f.prise.Nom + f.extension()
	return nom, os.Rename(f.provisoire(), filepath.Join(dossier, nom))
}

func (f *tournage) fermer() {
	f.capt.arreter()
	fermerApercu(f.apercu)
}

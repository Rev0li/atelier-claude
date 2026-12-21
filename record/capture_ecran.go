package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Filmer l'écran avec le son du PC : une démonstration, ou une réponse lue par
// claude-voix. Le fichier est une prise comme une autre : si on y parle, le
// montage la transcrit et garde sa voix ; sinon elle sert d'image.

const debutEcran = "ecran-"

// estEcran reconnaît un enregistrement d'écran, avec ou sans son dossier.
func estEcran(f string) bool {
	return estVideo(f) && strings.HasPrefix(filepath.Base(f), debutEcran)
}

type filmEcran struct {
	ep      *Episode
	fichier string
	cmd     *exec.Cmd
	depuis  time.Time
	fini    chan struct{} // fermé quand wf-recorder s'arrête
	erreurs bytes.Buffer  // à lire une fois fini
}

type (
	msgZoneEcran struct {
		ep   *Episode
		zone string // « x,y LxH » ; vide : choix annulé
		err  error
	}
	msgEcranLance struct {
		f   *filmEcran
		err error
	}
	msgEcranFini struct {
		f   *filmEcran
		err error
	}
)

// fenetres rend les fenêtres visibles, pour qu'un clic en choisisse une.
func fenetres() string {
	var ecrans []struct {
		ActiveWorkspace struct{ Id int }
	}
	var clients []struct {
		At, Size       [2]int
		Mapped, Hidden bool
		Workspace      struct{ Id int }
	}
	a, _ := exec.Command("hyprctl", "monitors", "-j").Output()
	b, _ := exec.Command("hyprctl", "clients", "-j").Output()
	if json.Unmarshal(a, &ecrans) != nil || json.Unmarshal(b, &clients) != nil {
		return ""
	}
	visibles := map[int]bool{}
	for _, e := range ecrans {
		visibles[e.ActiveWorkspace.Id] = true
	}
	var l strings.Builder
	for _, c := range clients {
		if c.Mapped && !c.Hidden && visibles[c.Workspace.Id] {
			fmt.Fprintf(&l, "%d,%d %dx%d\n", c.At[0], c.At[1], c.Size[0], c.Size[1])
		}
	}
	return l.String()
}

// zonePaire arrondit la zone : les encodeurs veulent des dimensions paires.
func zonePaire(s string) (string, error) {
	var x, y, l, h int
	if _, err := fmt.Sscanf(s, "%d,%d %dx%d", &x, &y, &l, &h); err != nil {
		return "", fmt.Errorf("zone illisible : %q", s)
	}
	l, h = l/2*2, h/2*2
	if l < 160 || h < 160 {
		return "", fmt.Errorf("zone trop petite : trace un cadre plus grand")
	}
	return fmt.Sprintf("%d,%d %dx%d", x, y, l, h), nil
}

func (m *modele) basculerEcran() tea.Cmd {
	if f := m.ecranFilme; f != nil {
		return func() tea.Msg { return msgEcranFini{f, f.arreter()} }
	}
	for _, c := range []string{"wf-recorder", "slurp"} {
		if _, err := exec.LookPath(c); err != nil {
			m.annoncer("✗ " + c + " est introuvable : sudo dnf install " + c)
			return nil
		}
	}
	m.annoncer("Clique une fenêtre, ou trace une zone. Échap pour annuler")
	e := m.ep
	return func() tea.Msg {
		// Un clic hors des fenêtres prend tout l'écran.
		cmd := exec.Command("slurp", "-o")
		cmd.Stdin = strings.NewReader(fenetres())
		out, err := cmd.Output()
		if err != nil { // Échap
			return msgZoneEcran{ep: e}
		}
		z, err := zonePaire(strings.TrimSpace(string(out)))
		return msgZoneEcran{e, z, err}
	}
}

func lancerFilmEcran(e *Episode, zone string) (*filmEcran, error) {
	sortie, err := exec.Command("pactl", "get-default-sink").Output()
	if err != nil {
		return nil, fmt.Errorf("sortie son introuvable : %w", err)
	}
	// La carte NVIDIA d'abord : elle ne ralentit pas la démonstration.
	for _, codec := range [][]string{{"-c", "h264_nvenc", "-x", "yuv420p", "-p", "cq=20"}, {"-c", "libx264", "-x", "yuv420p", "-p", "preset=ultrafast", "-p", "crf=18"}} {
		f := &filmEcran{ep: e, fini: make(chan struct{}), depuis: time.Now(),
			fichier: filepath.Join(e.Dossier, "prises", debutEcran+time.Now().Format("150405")+".mkv")}
		f.cmd = exec.Command("wf-recorder", append([]string{"-y", "-D", "-r", fmt.Sprint(ips), "-g", zone,
			"--audio=" + strings.TrimSpace(string(sortie)) + ".monitor", "-f", f.fichier}, codec...)...)
		f.cmd.Stderr = &f.erreurs
		f.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // un ctrl+c dans le terminal ne le coupe pas net
		if err = f.cmd.Start(); err != nil {
			return nil, err
		}
		go func() { _ = f.cmd.Wait(); close(f.fini) }()
		select {
		case <-f.fini:
			_ = os.Remove(f.fichier)
			l := strings.TrimSpace(f.erreurs.String())
			err = fmt.Errorf("wf-recorder : %s", l[max(len(l)-160, 0):])
		case <-time.After(time.Second):
			return f, nil
		}
	}
	return nil, err
}

func (f *filmEcran) arreter() error {
	_ = f.cmd.Process.Signal(os.Interrupt)
	select {
	case <-f.fini:
	case <-time.After(5 * time.Second):
		_ = f.cmd.Process.Kill()
		<-f.fini
	}
	if dureeVideo(f.fichier) == 0 {
		return fmt.Errorf("l'enregistrement est vide ou illisible : %s", filepath.Base(f.fichier))
	}
	return nil
}

func (m *modele) recevoirZone(msg msgZoneEcran) tea.Cmd {
	switch {
	case msg.err != nil:
		m.annoncer("✗ " + msg.err.Error())
	case msg.zone == "":
		m.annoncer("Enregistrement annulé")
	case m.ecranFilme == nil:
		return func() tea.Msg {
			f, err := lancerFilmEcran(msg.ep, msg.zone)
			return msgEcranLance{f, err}
		}
	}
	return nil
}

func (m *modele) recevoirEcran(msg tea.Msg) {
	switch msg := msg.(type) {
	case msgEcranLance:
		if msg.err != nil {
			m.annoncer("✗ " + msg.err.Error())
			return
		}
		if m.ecranFilme != nil { // deux choix de zone à la suite
			_ = msg.f.arreter()
			return
		}
		m.ecranFilme = msg.f
		m.annoncer("J'enregistre l'écran et le son du PC : s pour arrêter")
	case msgEcranFini:
		if m.ecranFilme != msg.f {
			return // déjà arrêté
		}
		m.ecranFilme = nil
		if msg.err != nil {
			m.annoncer("✗ " + msg.err.Error())
			return
		}
		m.annoncer("✓ Écran enregistré : " + filepath.Base(msg.f.fichier))
		if m.ep == msg.f.ep && m.ecran == ecranEpisode && m.ep.Etape == etapeTournage {
			for i, l := range m.ep.lignesTournage() {
				if l.ecran == filepath.Base(msg.f.fichier) {
					m.choisir(i)
				}
			}
		}
	}
}

// surveillerEcran remarque un enregistrement qui s'est arrêté tout seul.
func (m *modele) surveillerEcran() tea.Cmd {
	f := m.ecranFilme
	if f == nil {
		return nil
	}
	select {
	case <-f.fini:
		return func() tea.Msg { return msgEcranFini{f, f.arreter()} }
	default:
		return nil
	}
}

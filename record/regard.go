package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Le regard du réalisateur : des copies réduites des images, graduées en pixels
// de l'original, et des planches de la vidéo montée. Claude les ouvre avec Read.

const hauteurVue = 1.8 // une page plus haute que 1,8 fois sa largeur est vue en plusieurs morceaux

func taille(f string) (int, int) {
	l, h, _ := strings.Cut(strings.SplitN(dimensions(f), "\n", 2)[0], "x")
	a, _ := strconv.Atoi(l)
	b, _ := strconv.Atoi(strings.Trim(h, "x"))
	return a, b
}

// vues prépare ce qui manque et rend la liste à donner à Claude.
func vues(ctx context.Context, e *Episode) string {
	var fichiers []string
	for _, s := range []string{"images", "prises"} {
		for _, f := range e.fichiers(s) {
			fichiers = append(fichiers, s+"/"+f)
		}
	}
	lignes := make([]string, len(fichiers))
	places := make(chan struct{}, 3)
	var groupe sync.WaitGroup
	for i, f := range fichiers {
		groupe.Add(1)
		go func() {
			defer groupe.Done()
			places <- struct{}{}
			defer func() { <-places }()
			l, err := vue(ctx, e, f)
			if err != nil {
				l = f + " : illisible"
			}
			lignes[i] = l
		}()
	}
	groupe.Wait()
	return strings.Join(lignes, "\n")
}

func vue(ctx context.Context, e *Episode, f string) (string, error) {
	source := filepath.Join(e.Dossier, f)
	base := "montage/vues/" + strings.ReplaceAll(f, "/", "-")
	if err := os.MkdirAll(filepath.Join(e.Dossier, "montage", "vues"), 0o755); err != nil {
		return "", err
	}
	s, err := os.Stat(source)
	if err != nil {
		return "", err
	}
	// faire ne refait une vue que si l'original a changé.
	faire := func(nom string, args ...string) error {
		sortie := filepath.Join(e.Dossier, nom)
		if v, err := os.Stat(sortie); err == nil && v.ModTime().After(s.ModTime()) {
			return nil
		}
		_, err := commandeFfmpeg(ctx, append(args, "-frames:v", "1", "-update", "1", "-q:v", "3", sortie)...)
		return err
	}
	switch {
	case estAnimation(f):
		sortie := filepath.Join(e.Dossier, base+".jpg")
		if v, err := os.Stat(sortie); err != nil || !v.ModTime().After(s.ModTime()) {
			html, err := os.ReadFile(source)
			if err != nil {
				return "", err
			}
			if err := planche(ctx, e, string(html), sortie, 5); err != nil {
				return "", err
			}
		}
		return f + " (animation) : " + base + ".jpg, six instants", nil
	case estVideo(f):
		d := dureeVideo(source)
		l, h := taille(source)
		if d == 0 || l == 0 {
			return "", fmt.Errorf("vidéo vide")
		}
		err := faire(base+".jpg", "-i", source, "-vf", fmt.Sprintf("fps=%.5f,scale=600:-2,tile=3x2:padding=8:color=white", 6/d))
		return fmt.Sprintf("%s (vidéo de %.0f s, %dx%d) : %s.jpg, six instants régulièrement espacés", f, d, l, h, base), err
	case strings.HasSuffix(f, ".wav"):
		return f + " (son seul)", nil
	}
	l, h := taille(source)
	if l == 0 || h == 0 {
		return "", fmt.Errorf("image illisible")
	}
	haut := h
	if float64(h) > hauteurVue*float64(l) {
		haut = int(hauteurVue * float64(l))
	}
	var noms []string
	for y := 0; y < h && len(noms) < 12; y += haut {
		nom := base + ".jpg"
		if haut < h {
			nom = fmt.Sprintf("%s-%d.jpg", base, len(noms)+1)
		}
		ici := min(haut, h-y)
		if err := faire(nom, "-i", source, "-vf", fmt.Sprintf("crop=%d:%d:0:%d,", l, ici, y)+graduer(l, ici, y)); err != nil {
			return "", err
		}
		if haut < h {
			nom += fmt.Sprintf(" (y de %d à %d)", y, y+ici)
		}
		noms = append(noms, nom)
	}
	return fmt.Sprintf("%s (%dx%d) : %s", f, l, h, strings.Join(noms, ", ")), nil
}

// graduer réduit l'image et y trace une grille, en pixels de l'original.
func graduer(l, h, y0 int) string {
	z := min(1500/float64(l), 1600/float64(h), 1)
	pas := 100
	for _, p := range []int{200, 400, 500, 1000} {
		if float64(pas)*z < 90 {
			pas = p
		}
	}
	res := []string{fmt.Sprintf("scale=%d:-2", int(float64(l)*z))}
	texte := func(n int, x, y string) string {
		return fmt.Sprintf("drawtext=text=%d:x=%s:y=%s:fontsize=20:fontcolor=white:box=1:boxcolor=red@0.8:boxborderw=3", n, x, y)
	}
	for x := pas; x < l; x += pas {
		p := int(float64(x) * z)
		res = append(res, fmt.Sprintf("drawbox=x=%d:y=0:w=1:h=ih:color=red@0.35:t=fill", p), texte(x, strconv.Itoa(p+2), "2"))
	}
	for y := (y0/pas + 1) * pas; y < y0+h; y += pas {
		p := int(float64(y-y0) * z)
		res = append(res, fmt.Sprintf("drawbox=x=0:y=%d:w=iw:h=1:color=red@0.35:t=fill", p), texte(y, "2", strconv.Itoa(p+2)))
	}
	return strings.Join(res, ",")
}

// relecture fait des planches de la vidéo montée : trois instants par plan.
func relecture(ctx context.Context, e *Episode, voix map[string][]Phrase, d Decoupage, video, tmp string) (string, error) {
	type instant struct {
		plan int
		t    float64
	}
	var instants []instant
	var texte strings.Builder
	t := 0.0
	l := decouper(e, voix, d)
	for i := 0; i < len(l); {
		plan, debut := l[i].plan, t
		var dit []string
		for ; i < len(l) && l[i].plan == plan; i++ {
			dit = append(dit, l[i].phrase.texte())
			t += float64(l[i].images) / ips
		}
		for _, p := range []float64{0.12, 0.5, 0.9} {
			instants = append(instants, instant{plan + 1, debut + p*(t-debut)})
		}
		image := d.Plans[plan].Image
		if image == "" {
			image = "son visage"
			if estEcran(d.Plans[plan].Prise) {
				image = "l'enregistrement d'écran, avec sa voix"
			}
		}
		fmt.Fprintf(&texte, "plan %d, de %.1f à %.1f s, %s : « %s »\n", plan+1, debut, t, image, strings.Join(dit, " "))
	}
	erreurs := make([]error, len(instants))
	places := make(chan struct{}, 3)
	var groupe sync.WaitGroup
	for i, x := range instants {
		groupe.Add(1)
		go func() {
			defer groupe.Done()
			places <- struct{}{}
			defer func() { <-places }()
			_, erreurs[i] = commandeFfmpeg(ctx, "-ss", fmt.Sprintf("%.2f", x.t), "-i", video, "-frames:v", "1", "-update", "1",
				"-vf", fmt.Sprintf("scale=320:-2,drawtext=text='plan %d  %.1f s':x=6:y=6:fontsize=20:fontcolor=white:box=1:boxcolor=red:boxborderw=4", x.plan, x.t),
				filepath.Join(tmp, fmt.Sprintf("i%03d.png", i)))
		}()
	}
	groupe.Wait()
	for _, err := range erreurs {
		if err != nil {
			return "", err
		}
	}
	// Quatre plans par planche, en deux rangées.
	if _, err := commandeFfmpeg(ctx, "-framerate", "1", "-i", filepath.Join(tmp, "i%03d.png"),
		"-vf", "tile=6x2:padding=6:color=white", "-q:v", "3", filepath.Join(tmp, "planche-%d.jpg")); err != nil {
		return "", err
	}
	planches, _ := filepath.Glob(filepath.Join(tmp, "planche-*.jpg"))
	return texte.String() + "\nPLANCHES À OUVRIR :\n" + strings.Join(planches, "\n"), nil
}

// ---- les questions avant de monter -----------------------------------------

type Option struct {
	Texte string `json:"texte"`
	Image string `json:"image"`
}

type Question struct {
	Question string   `json:"question"`
	Options  []Option `json:"options"`
}

// Attente garde un montage suspendu à ses réponses.
type Attente struct {
	Session string `json:"session"` // conversation de Claude à reprendre
	Retours string `json:"retours"`
}

func (e *Episode) cheminChoix() string { return filepath.Join(e.Dossier, "montage", "choix.jpg") }

func texteQuestions(l []Question) string {
	var b strings.Builder
	for i, q := range l {
		fmt.Fprintf(&b, "\n\n%d. %s", i+1, q.Question)
		for j, o := range q.Options {
			fmt.Fprintf(&b, "\n   %d%c. %s", i+1, 'a'+j%26, o.Texte)
			if o.Image != "" {
				b.WriteString(" (" + filepath.Base(o.Image) + ")")
			}
		}
	}
	return b.String()
}

// dessinerChoix met côte à côte les images proposées, avec leur repère (1a, 1b…).
func dessinerChoix(ctx context.Context, e *Episode, l []Question) {
	_ = os.Remove(e.cheminChoix())
	connues := map[string]bool{}
	for _, s := range []string{"images", "prises"} {
		for _, f := range e.fichiers(s) {
			connues[s+"/"+f] = true
		}
	}
	var args, pieces []string
	var entrees string
	for i, q := range l {
		for j, o := range q.Options {
			if !connues[o.Image] || strings.HasSuffix(o.Image, ".wav") {
				continue
			}
			source := filepath.Join(e.Dossier, o.Image)
			if estAnimation(o.Image) || estVideo(o.Image) {
				source = filepath.Join(e.Dossier, "montage", "vues", strings.ReplaceAll(o.Image, "/", "-")+".jpg")
			}
			n := len(pieces)
			args = append(args, "-i", source)
			pieces = append(pieces, fmt.Sprintf("[%d:v]format=rgb24,scale=620:900:force_original_aspect_ratio=decrease,pad=640:980:(ow-iw)/2:70:color=0x14151c,setsar=1,drawtext=text=%d%c:x=20:y=12:fontsize=44:fontcolor=white[c%d]", n, i+1, 'a'+j%26, n))
			entrees += fmt.Sprintf("[c%d]", n)
		}
	}
	if len(pieces) == 0 {
		return
	}
	fin := "[c0]null"
	if len(pieces) > 1 {
		fin = fmt.Sprintf("%shstack=%d", entrees, len(pieces))
	}
	// Sans planche, les noms des fichiers restent dans la question.
	_, _ = commandeFfmpeg(ctx, append(args, "-filter_complex", strings.Join(pieces, ";")+";"+fin, "-frames:v", "1", "-update", "1", "-q:v", "3", e.cheminChoix())...)
}

// ---- le zoom ---------------------------------------------------------------

const (
	cadreL, cadreH = 1000, 1080 // la fenêtre où l'on voit une zone, au-dessus des sous-titres
	cadreX, cadreY = 40, 230
)

// pageZoom montre une zone d'une image, avec un mouvement doux jusqu'à une autre.
const pageZoom = `<!DOCTYPE html><meta charset="utf-8"><style>
body{margin:0;width:1080px;height:1920px;background:#14151c;overflow:hidden}
div{position:absolute;left:%dpx;top:%dpx;width:%dpx;height:%dpx;overflow:hidden;border-radius:28px}
img{position:absolute;left:0;top:0;width:%dpx;height:%dpx;max-width:none;transform-origin:0 0}
</style><div><img src="{{%s}}"></div><script>
const A=%s,B=%s,W=%d,H=%d,L=%d,HH=%d,im=document.querySelector("img");
function dessiner(t,d){
  let p=Math.min(Math.max((t/d-.12)/.76,0),1);p=p*p*(3-2*p);
  const m=(i)=>A[i]+(B[i]-A[i])*p, e=(a)=>Math.min(W/a[2],H/a[3]);
  const s=Math.exp(Math.log(e(A))+(Math.log(e(B))-Math.log(e(A)))*p);
  const cale=(c,f,total)=>total*s<=f?(f-total*s)/2:Math.min(Math.max(f/2-c*s,f-total*s),0);
  const x=cale(m(0)+m(2)/2,W,L),y=cale(m(1)+m(3)/2,H,HH);
  im.style.transform="translate("+x+"px,"+y+"px) scale("+s+")";
}</script>`

func htmlZoom(image string, l, h int, zone, fin []int) string {
	if len(fin) == 0 { // un léger rapprochement, pour que l'image vive
		dx, dy := zone[2]/50, zone[3]/50
		fin = []int{zone[0] + dx, zone[1] + dy, zone[2] - 2*dx, zone[3] - 2*dy}
	}
	liste := func(z []int) string { return strings.ReplaceAll(fmt.Sprint(z), " ", ",") }
	return fmt.Sprintf(pageZoom, cadreX, cadreY, cadreL, cadreH, l, h, image, liste(zone), liste(fin), cadreL, cadreH, l, h)
}

func verifierZone(nom string, z []int, l, h int) error {
	if len(z) == 0 {
		return nil
	}
	if len(z) != 4 || z[0] < 0 || z[1] < 0 || z[2] < 200 || z[3] < 100 || z[0]+z[2] > l || z[1]+z[3] > h {
		return fmt.Errorf("%s %v : il faut [x, y, largeur, hauteur] dans l'image de %dx%d, 200x100 au moins", nom, z, l, h)
	}
	return nil
}

// ---- le son ----------------------------------------------------------------

// sonNet enlève le bruit de fond d'une prise. Le bruit est appris pendant le
// compte à rebours, où personne ne parle ; c'est bien plus efficace qu'un filtre
// qui le devine sous la voix.
func sonNet(ctx context.Context, e *Episode, prise string, phrases []Phrase) (string, error) {
	source := filepath.Join(e.Dossier, "prises", prise)
	sortie := filepath.Join(e.Dossier, "montage", ".net-"+prise+".wav")
	s, err := os.Stat(source)
	if err != nil {
		return "", err
	}
	if v, err := os.Stat(sortie); err == nil && v.ModTime().After(s.ModTime()) {
		return sortie, nil
	}
	const debut = 1.0 // avant, c'est le « ploc » du micro
	fin := compteARebours.Seconds() - 0.2
	if len(phrases) > 0 {
		fin = min(fin, phrases[0].Debut-0.4)
	}
	filtre := "afftdn=nr=14:nf=-45:tn=1" // pas assez de silence pour apprendre
	if fin-debut >= 0.6 {
		filtre = fmt.Sprintf("asendcmd=c='%.1f afftdn sn start; %.1f afftdn sn stop',afftdn=nr=20:nf=-45", debut, fin)
	}
	tmp := strings.TrimSuffix(sortie, ".wav") + ".tmp.wav"
	if _, err := commandeFfmpeg(ctx, "-i", source, "-vn", "-ac", "1", "-af", "aresample=48000,highpass=f=80,"+filtre, tmp); err != nil {
		return "", err
	}
	return sortie, os.Rename(tmp, sortie)
}

func dureeVideo(f string) float64 {
	out, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", f).Output()
	return nombre(strings.TrimSpace(string(out)))
}

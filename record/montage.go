package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Le montage : Claude choisit des phrases et des images (le découpage), ce
// fichier coupe, sous-titre et assemble. Claude ne touche jamais à ffmpeg.

type Plan struct {
	Prise     string `json:"prise"`
	Phrases   []int  `json:"phrases"`
	FinApres  string `json:"fin_apres"` // derniers mots gardés de la dernière phrase
	Image     string `json:"image"`
	Titre     string `json:"titre"`
	SousTitre string `json:"sous_titre"`
}

type Correction struct {
	Lu    string `json:"lu"`
	Juste string `json:"juste"`
}

type Decoupage struct {
	Reponse     string       `json:"reponse"`
	Plans       []Plan       `json:"plans"`
	Corrections []Correction `json:"corrections"`
}

const tacheMontage = `ÉTAPE MONTAGE. Tu choisis ce qui reste dans la vidéo ; un programme coupe, sous-titre et assemble.
On te donne le script, la transcription de chaque prise en phrases numérotées (coupées aux silences, qui seront retirés), et les images disponibles.

Le but : une vidéo verticale de 35 à 60 secondes, sur UN seul sujet, qu'on comprend sans rien connaître et qu'on regarde jusqu'au bout.
- Commence par la phrase la plus forte. Coupe sans regret : essais ratés, répétitions (garde le meilleur essai, souvent le dernier), digressions, détails techniques.
- Les phrases mises bout à bout doivent former un récit fluide et des phrases complètes. Relis-les à voix haute dans ta tête avant de répondre. Tu peux changer l'ordre ou prendre une phrase dans une autre prise.
- Le script est l'intention ; ce qu'il a vraiment dit l'emporte.

plans : dans l'ordre de la vidéo.
- prise : nom exact du fichier. phrases : numéros de cette prise, dans l'ordre voulu.
- fin_apres : vide, sauf si la dernière phrase du plan finit mal (hésitation, mot en suspens) : recopie alors les 2 ou 3 derniers mots à garder, la suite est coupée. Préfère cela à jeter une phrase utile au récit.
- image : vide pour montrer la prise elle-même. Sinon le chemin exact d'une image ou d'une prise sans parole, montrée pendant qu'on entend la voix. Elle doit illustrer ce qui est dit à cet instant. Change d'image toutes les 3 à 6 secondes. Une prise de voix seule (.wav) sans image donne de grands mots sur fond sombre : 4 secondes de suite au plus.
- titre : 2 à 5 mots affichés en haut pendant le plan, rarement ; sinon vide.
- sous_titre : vide, car les sous-titres viennent de la voix. Seulement pour une phrase en anglais : sa traduction française.
corrections : mots mal transcrits à corriger dans les sous-titres (lu : tel qu'écrit, juste : la bonne graphie).
reponse : 60 mots au plus, texte simple. Ce que raconte cette version, ce que tu as coupé, ce qui manque (image ou phrase à refaire). Si ses retours demandent une chose que tu ne peux pas faire ainsi (musique, nouvelles prises, changer de sujet), dis-le et dis quoi faire ; si rien ne change dans la vidéo, rends plans vide.`

const schemaMontage = `{"type":"object","additionalProperties":false,"required":["reponse","plans","corrections"],"properties":{"reponse":{"type":"string"},"plans":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["prise","phrases","fin_apres","image","titre","sous_titre"],"properties":{"prise":{"type":"string"},"phrases":{"type":"array","items":{"type":"integer"}},"fin_apres":{"type":"string"},"image":{"type":"string"},"titre":{"type":"string"},"sous_titre":{"type":"string"}}}},"corrections":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["lu","juste"],"properties":{"lu":{"type":"string"},"juste":{"type":"string"}}}}}}`

// monter rend le compte rendu et vrai si une nouvelle vidéo existe.
func monter(ctx context.Context, e *Episode, version int, retours string) (string, bool, error) {
	ctx, fin := context.WithTimeout(ctx, 30*time.Minute)
	defer fin()
	voix, err := transcrire(ctx, e)
	if err != nil {
		return "", false, err
	}
	demande := demandeMontage(e, voix, retours)
	var d Decoupage
	for essai := 0; ; essai++ {
		d = Decoupage{}
		if err := demander(ctx, e.Dossier, tacheMontage, demande, schemaMontage, &d); err != nil {
			return "", false, err
		}
		if len(d.Plans) == 0 && retours != "" {
			return d.Reponse, false, nil
		}
		err := verifier(e, voix, d)
		if err == nil {
			break
		}
		if essai == 1 {
			return "", false, fmt.Errorf("découpage impossible : %w", err)
		}
		demande += "\n\nTON DÉCOUPAGE PRÉCÉDENT EST REFUSÉ : " + err.Error()
	}
	duree, err := assembler(ctx, e, voix, d, version)
	if err != nil {
		return "", false, err
	}
	brut, _ := json.MarshalIndent(d, "", "  ")
	_ = ecrire(filepath.Join(e.Dossier, "montage", fmt.Sprintf("v%d.json", version)), brut)
	return fmt.Sprintf("%s\n\nDurée : %.0f secondes.", d.Reponse, duree), true, nil
}

func demandeMontage(e *Episode, voix map[string][]Phrase, retours string) string {
	var b strings.Builder
	b.WriteString("SCRIPT :\n" + e.script() + "\n\nPRISES PARLÉES :\n")
	var muettes []string
	for _, f := range e.fichiers("prises") {
		if len(voix[f]) == 0 {
			muettes = append(muettes, "prises/"+f)
			continue
		}
		fmt.Fprintf(&b, "\n%s\n", f)
		for i, p := range voix[f] {
			fmt.Fprintf(&b, "%d. (%.1f s) %s\n", i+1, p.Fin-p.Debut, p.texte())
		}
	}
	b.WriteString("\nIMAGES DISPONIBLES :\n")
	for _, f := range e.fichiers("images") {
		b.WriteString("images/" + f + "\n")
	}
	b.WriteString(strings.Join(muettes, "\n") + "\n")
	if retours != "" {
		avant, _ := os.ReadFile(filepath.Join(e.Dossier, "montage", fmt.Sprintf("v%d.json", e.Version)))
		b.WriteString("\nTA VERSION PRÉCÉDENTE :\n" + string(avant) + "\n\nSES RETOURS, à appliquer :\n" + retours)
	}
	return b.String()
}

func verifier(e *Episode, voix map[string][]Phrase, d Decoupage) error {
	if len(d.Plans) == 0 {
		return fmt.Errorf("aucun plan")
	}
	permises := map[string]bool{"": true}
	for _, s := range []string{"images", "prises"} {
		for _, f := range e.fichiers(s) {
			permises[s+"/"+f] = true
		}
	}
	for i, p := range d.Plans {
		if len(p.Phrases) == 0 {
			return fmt.Errorf("plan %d : aucune phrase", i+1)
		}
		for _, n := range p.Phrases {
			if n < 1 || n > len(voix[p.Prise]) {
				return fmt.Errorf("plan %d : la phrase %d de « %s » n'existe pas", i+1, n, p.Prise)
			}
		}
		if _, ok := raccourcir(voix[p.Prise][p.Phrases[len(p.Phrases)-1]-1], p.FinApres); !ok {
			return fmt.Errorf("plan %d : « %s » n'est pas dans la dernière phrase", i+1, p.FinApres)
		}
		if !permises[p.Image] {
			return fmt.Errorf("plan %d : l'image « %s » n'existe pas", i+1, p.Image)
		}
	}
	return nil
}

// ---- assemblage ------------------------------------------------------------

const ips = 30

// morceau est une phrase à l'écran. Sa durée est un nombre entier d'images, pour
// que le son et l'image ne se décalent jamais.
type morceau struct {
	plan   int
	phrase Phrase
	prise  string
	source string // image montrée, vide pour la prise elle-même
	debut  float64
	images int
	avance int // images déjà montrées de cette source dans le plan, ou dans la vidéo
	total  int // images que la source occupe dans le plan
	zoome  bool
}

func decouper(e *Episode, voix map[string][]Phrase, d Decoupage) []morceau {
	var l []morceau
	montre := map[string]int{}
	for i, p := range d.Plans {
		premier, dansPlan := len(l), 0
		for j, n := range p.Phrases {
			ph := voix[p.Prise][n-1]
			if j == len(p.Phrases)-1 {
				ph, _ = raccourcir(ph, p.FinApres)
			}
			// Un peu d'air autour de la voix, sans mordre sur la phrase voisine.
			debut, fin := max(ph.Debut-0.1, 0), ph.Fin+0.16
			m := morceau{plan: i, phrase: ph, prise: filepath.Join(e.Dossier, "prises", p.Prise), debut: debut,
				images: int((fin-debut)*ips + 0.5), zoome: j%2 == 1}
			if p.Image != "" {
				m.source = filepath.Join(e.Dossier, p.Image)
			}
			m.avance = dansPlan
			if estVideo(p.Image) {
				m.avance = montre[p.Image]
				montre[p.Image] += m.images
			}
			dansPlan += m.images
			l = append(l, m)
		}
		for k := premier; k < len(l); k++ {
			l[k].total = dansPlan
		}
	}
	return l
}

// raccourcir coupe la phrase après les mots donnés ; faux s'ils n'y sont pas.
func raccourcir(p Phrase, apres string) (Phrase, bool) {
	voulus := strings.Fields(apres)
	if len(voulus) == 0 {
		return p, true
	}
	for i := len(p.Mots) - len(voulus); i >= 0; i-- {
		k := 0
		for k < len(voulus) && nu(p.Mots[i+k].Texte) == nu(voulus[k]) {
			k++
		}
		if k == len(voulus) {
			if i+k < len(p.Mots) {
				p.Fin = p.Mots[i+k].T - 0.22 // l'instant donné est au cœur du mot suivant, et decouper ajoute 0,16 s
				p.Mots = p.Mots[:i+k]
			}
			return p, true
		}
	}
	return p, false
}

func estVideo(f string) bool {
	switch strings.ToLower(filepath.Ext(f)) {
	case ".mkv", ".mp4", ".mov", ".webm":
		return true
	}
	return false
}

const (
	remplir = "scale=1080:1920:force_original_aspect_ratio=increase:flags=lanczos,crop=1080:1920"
	format  = "fps=30,setsar=1,scale=out_range=tv,format=yuv420p"
)

// arguments fabrique la commande qui rend un morceau, image et son.
func (m morceau) arguments(sortie string) []string {
	duree := float64(m.images) / ips
	a := []string{"-v", "error", "-ss", fmt.Sprintf("%.3f", m.debut), "-i", m.prise}
	var image string
	switch {
	case m.source == "" && !estVideo(m.prise):
		a = append(a, "-f", "lavfi", "-i", "color=c=0x15151a:s=1080x1920:r=30")
		image = "[1:v]" + format
	case m.source == "":
		image = "[0:v]" + remplir
		if m.zoome { // recadrage léger : il cache la coupe entre deux phrases
			image += ",crop=iw/1.1:ih/1.1:(iw-ow)/2:(ih-oh)*0.4,scale=1080:1920:flags=lanczos"
		}
		image += "," + format
	case estVideo(m.source):
		// Les 4 premières secondes d'une prise sont le compte à rebours.
		a = append(a, "-stream_loop", "-1", "-ss", fmt.Sprintf("%.3f", 4+float64(m.avance)/ips), "-i", m.source)
		image = "[1:v]" + remplir + "," + format
	default:
		// Capture entière au-dessus des sous-titres, sur la couleur de son coin,
		// avec un zoom lent et continu.
		a = append(a, "-i", m.source)
		image = fmt.Sprintf("[1:v]format=rgb24,split[x][y];"+
			"[x]crop=8:8:0:0,scale=2160:3840:flags=neighbor[fond];"+
			"[y]scale=2040:2260:force_original_aspect_ratio=decrease:flags=lanczos[net];"+
			"[fond][net]overlay=(W-w)/2:380+(2260-h)/2:format=gbrp,zoompan=z='1+0.05*(on+%d)/%d':x='(iw-iw/zoom)/2':y='(ih-ih/zoom)*0.4':d=%d:s=1080x1920:fps=30,%s",
			m.avance, max(m.total, 1), m.images, format)
	}
	son := fmt.Sprintf("[0:a]aresample=48000,aformat=channel_layouts=mono,highpass=f=80,afftdn=nr=10,apad,atrim=duration=%.4f,afade=t=in:d=0.02,afade=t=out:st=%.4f:d=0.04[a]", duree, duree-0.04)
	return append(a, "-filter_complex", image+"[v];"+son, "-map", "[v]", "-map", "[a]",
		"-frames:v", fmt.Sprint(m.images), "-t", fmt.Sprintf("%.4f", duree),
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "12", "-c:a", "pcm_s16le", "-ar", "48000", sortie)
}

func assembler(ctx context.Context, e *Episode, voix map[string][]Phrase, d Decoupage, version int) (float64, error) {
	dossier := filepath.Join(e.Dossier, "montage")
	tmp, err := os.MkdirTemp(dossier, ".morceaux-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	l := decouper(e, voix, d)
	erreurs := make([]error, len(l))
	places := make(chan struct{}, 3)
	var groupe sync.WaitGroup
	for i, m := range l {
		groupe.Add(1)
		go func() {
			defer groupe.Done()
			places <- struct{}{}
			defer func() { <-places }()
			_, erreurs[i] = commandeFfmpeg(ctx, m.arguments(filepath.Join(tmp, fmt.Sprintf("%03d.mkv", i)))...)
		}()
	}
	groupe.Wait()
	var liste strings.Builder
	images := 0
	for i, m := range l {
		if erreurs[i] != nil {
			return 0, erreurs[i]
		}
		fmt.Fprintf(&liste, "file '%03d.mkv'\n", i)
		images += m.images
	}
	if err := os.WriteFile(filepath.Join(tmp, "liste.txt"), []byte(liste.String()), 0o644); err != nil {
		return 0, err
	}
	// Le chemin du fichier .ass passe dans un filtre : un nom simple, sans rien à échapper.
	ass := filepath.Join(tmp, "s.ass")
	if err := os.WriteFile(ass, []byte(sousTitres(l, d)), 0o644); err != nil {
		return 0, err
	}
	relatif := strings.NewReplacer(`\`, `\\`, `'`, `\'`, ":", `\:`, ",", `\,`).Replace(ass)
	sortie := filepath.Join(dossier, fmt.Sprintf("v%d.mp4", version))
	provisoire := filepath.Join(tmp, "video.mp4")
	rendre := func(encodeur ...string) error {
		a := append([]string{"-v", "error", "-f", "concat", "-safe", "0", "-i", filepath.Join(tmp, "liste.txt"),
			"-vf", "subtitles=filename=" + relatif,
			"-af", "acompressor=threshold=-24dB:ratio=3:attack=8:release=120:makeup=4,loudnorm=I=-14:TP=-1.5:LRA=9,aresample=48000"}, encodeur...)
		_, err := commandeFfmpeg(ctx, append(a, "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "192k", "-ac", "2", "-movflags", "+faststart", provisoire)...)
		return err
	}
	if rendre("-c:v", "h264_nvenc", "-preset", "p5", "-rc", "vbr", "-cq", "21", "-b:v", "0") != nil { // pas de carte NVIDIA, ou mémoire pleine
		if err := rendre("-c:v", "libx264", "-preset", "veryfast", "-crf", "19"); err != nil {
			return 0, err
		}
	}
	return float64(images) / ips, os.Rename(provisoire, sortie)
}

// ---- sous-titres -----------------------------------------------------------

const enteteAss = `[Script Info]
ScriptType: v4.00+
PlayResX: 1080
PlayResY: 1920
WrapStyle: 0

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, OutlineColour, BackColour, Bold, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV
Style: Voix,Montserrat,88,&H00FFFFFF,&H00101010,&H80000000,-1,1,6,2,2,90,90,470
Style: Grand,Montserrat,112,&H00FFFFFF,&H00101010,&H80000000,-1,1,0,0,5,90,90,0
Style: Titre,Montserrat,58,&H00FFFFFF,&H00303030,&H00303030,-1,3,18,0,8,90,90,110

[Events]
Format: Layer, Start, End, Style, Text
`

func sousTitres(l []morceau, d Decoupage) string {
	type ligne struct {
		debut, fin   float64
		style, texte string
	}
	var lignes []ligne
	t := 0.0
	var depart float64
	for i, m := range l {
		plan := d.Plans[m.plan]
		duree := float64(m.images) / ips
		if i == 0 || l[i-1].plan != m.plan {
			depart = t
		}
		if plan.SousTitre == "" {
			style := "Voix"
			if m.source == "" && !estVideo(m.prise) {
				style = "Grand"
			}
			groupes := grouper(corriger(m.phrase.Mots, d.Corrections))
			for g, mots := range groupes {
				debut, fin := t, t+duree
				if g > 0 {
					debut = t + max(mots[0].T-0.08-m.debut, 0)
				}
				if g+1 < len(groupes) {
					fin = t + max(groupes[g+1][0].T-0.08-m.debut, 0)
				}
				if fin > debut {
					lignes = append(lignes, ligne{debut, fin, style, Phrase{Mots: mots}.texte()})
				}
			}
		}
		t += duree
		if i+1 < len(l) && l[i+1].plan == m.plan {
			continue
		}
		if plan.SousTitre != "" {
			lignes = append(lignes, ligne{depart, t, "Voix", plan.SousTitre})
		}
		if plan.Titre != "" {
			lignes = append(lignes, ligne{depart, t, "Titre", plan.Titre})
		}
	}
	sort.SliceStable(lignes, func(i, j int) bool { return lignes[i].debut < lignes[j].debut })
	var b strings.Builder
	b.WriteString(enteteAss)
	for _, x := range lignes {
		texte := strings.NewReplacer("{", "(", "}", ")", `\`, "/", "\n", " ").Replace(x.texte)
		fmt.Fprintf(&b, "Dialogue: 0,%s,%s,%s,%s\n", horodate(x.debut), horodate(x.fin), x.style, texte)
	}
	return b.String()
}

func horodate(t float64) string {
	c := int(t*100 + 0.5)
	return fmt.Sprintf("%d:%02d:%02d.%02d", c/360000, c/6000%60, c/100%60, c%100)
}

// grouper fait des sous-titres courts, coupés à la ponctuation.
func grouper(mots []Mot) [][]Mot {
	var res [][]Mot
	taille := 0
	for _, m := range mots {
		n := utf8.RuneCountInString(m.Texte)
		if k := len(res); k > 0 && taille+1+n <= 22 && !strings.ContainsAny(res[k-1][len(res[k-1])-1].Texte, ".,?!:;") {
			res[k-1] = append(res[k-1], m)
			taille += 1 + n
			continue
		}
		res = append(res, []Mot{m})
		taille = n
	}
	return res
}

// nu est le mot sans ponctuation ni majuscule, pour comparer.
func nu(s string) string { return strings.ToLower(strings.Trim(s, ".,?!:;…«»\" ")) }

// corriger remplace une suite de mots mal transcrite par la bonne, en gardant
// l'instant du premier mot et la ponctuation finale.
func corriger(mots []Mot, corrections []Correction) []Mot {
	for _, c := range corrections {
		lu := strings.Fields(c.Lu)
		if len(lu) == 0 || strings.TrimSpace(c.Juste) == "" {
			continue
		}
		var res []Mot
		for i := 0; i < len(mots); {
			k := 0
			for k < len(lu) && i+k < len(mots) && nu(mots[i+k].Texte) == nu(lu[k]) {
				k++
			}
			if k < len(lu) {
				res = append(res, mots[i])
				i++
				continue
			}
			dernier := mots[i+k-1].Texte
			fin := dernier[len(strings.TrimRight(dernier, ".,?!:;…")):]
			res = append(res, Mot{mots[i].T, strings.TrimRight(strings.TrimSpace(c.Juste), ".,?!:;…") + fin})
			i += k
		}
		mots = res
	}
	return mots
}

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// La musique et les bruitages viennent d'une bibliothèque commune à tous les
// épisodes : ~/Videos/montage/sons, ou le dossier « sons » des réglages.
// musiques/*.wav et bruitages/*.wav, plus sons.md : une ligne « nom : ce que
// c'est » par fichier, que Claude lit pour choisir.
//
// Niveaux attendus : une musique vers -19 LUFS ; les bruitages au niveau voulu
// les uns par rapport aux autres. Le programme les baisse sous la voix.

type Musique struct {
	Nom    string  `json:"nom"`    // vide : pas de musique
	Volume float64 `json:"volume"` // en dB, autour du niveau habituel : de -12 à +6
	Jusqua int     `json:"jusqua"` // le plan où elle s'arrête ; 0 : jusqu'à la fin
}

type Bruitage struct {
	Son      string  `json:"son"`
	Plan     int     `json:"plan"`     // à partir de 1
	Mot      string  `json:"mot"`      // le mot du plan où il tombe ; vide : début du plan
	Decalage float64 `json:"decalage"` // secondes ajoutées, par exemple un clic dans une animation
}

const (
	niveauMusique   = -10.5 // dB, pour une musique à -19 LUFS : environ 23 dB sous la voix
	niveauBruitages = -12.0
)

func dossierSons() string {
	if d := lireReglages().Sons; d != "" {
		return d
	}
	return filepath.Join(racine(), "sons")
}

// sons liste les fichiers d'une partie de la bibliothèque, sans extension.
func sons(partie string) []string {
	var l []string
	for _, f := range listeFichiers(filepath.Join(dossierSons(), partie)) {
		if strings.EqualFold(filepath.Ext(f), ".wav") {
			l = append(l, strings.TrimSuffix(f, filepath.Ext(f)))
		}
	}
	sort.Strings(l)
	return l
}

func listeFichiers(d string) []string {
	entrees, _ := os.ReadDir(d)
	var l []string
	for _, e := range entrees {
		if !e.IsDir() {
			l = append(l, e.Name())
		}
	}
	return l
}

func cheminSon(partie, nom string) string {
	return filepath.Join(dossierSons(), partie, nom+".wav")
}

// texteSons présente la bibliothèque à Claude.
func texteSons() string {
	m, b := sons("musiques"), sons("bruitages")
	if len(m)+len(b) == 0 {
		return "Aucune : la bibliothèque de sons est vide, rends musique.nom vide et bruitages vide."
	}
	notes, _ := os.ReadFile(filepath.Join(dossierSons(), "sons.md"))
	return fmt.Sprintf("musiques : %s\nbruitages : %s\n%s", strings.Join(m, ", "), strings.Join(b, ", "), strings.TrimSpace(string(notes)))
}

func verifierSons(l []morceau, d Decoupage) error {
	plans := 0
	if len(l) > 0 {
		plans = l[len(l)-1].plan + 1
	}
	if m := d.Musique; m.Nom != "" {
		if _, err := os.Stat(cheminSon("musiques", m.Nom)); err != nil {
			return fmt.Errorf("la musique « %s » n'existe pas", m.Nom)
		}
		if m.Volume < -12 || m.Volume > 6 {
			return fmt.Errorf("volume de musique %.1f, hors de -12 à 6", m.Volume)
		}
		if m.Jusqua < 0 || m.Jusqua > plans {
			return fmt.Errorf("musique jusqu'au plan %d, qui n'existe pas", m.Jusqua)
		}
	}
	for _, b := range d.Bruitages {
		if _, err := os.Stat(cheminSon("bruitages", b.Son)); err != nil {
			return fmt.Errorf("le bruitage « %s » n'existe pas", b.Son)
		}
		if _, ok := instant(l, b.Plan, b.Mot); !ok {
			return fmt.Errorf("bruitage « %s » : le mot « %s » n'est pas dans le plan %d", b.Son, b.Mot, b.Plan)
		}
	}
	return nil
}

// instant donne la seconde de la vidéo où commence le plan, ou le mot dans ce plan.
func instant(l []morceau, plan int, mot string) (float64, bool) {
	images := 0
	for _, m := range l {
		t := float64(images) / ips
		images += m.images
		if m.plan != plan-1 {
			continue
		}
		voulu := strings.Fields(mot)
		if len(voulu) == 0 {
			return t, true
		}
		for _, w := range m.phrase.Mots {
			if nu(w.Texte) == nu(voulu[0]) {
				return t + max(w.T-m.debut, 0)/m.vitesse, true
			}
		}
	}
	return 0, false
}

// mixage rend les entrées ffmpeg à ajouter après la vidéo assemblée (entrée 0),
// et le filtre qui pose la musique et les bruitages sous la voix [voix] ; il
// sort [a]. Rien à ajouter : des listes vides et un simple renommage.
func mixage(l []morceau, d Decoupage, duree float64) ([]string, string) {
	var entrees []string
	var f strings.Builder
	pistes := []string{"[voix]"}
	n := 1
	if m := d.Musique; m.Nom != "" {
		fin := duree
		if m.Jusqua > 0 {
			fin, _ = instant(l, m.Jusqua, "")
		}
		entrees = append(entrees, "-stream_loop", "-1", "-i", cheminSon("musiques", m.Nom))
		fmt.Fprintf(&f, "[voix]asplit[v0][cle];[v0]anull[voixm];"+
			"[%d:a]aresample=48000,aformat=channel_layouts=stereo,atrim=0:%.3f,afade=t=in:d=0.25,afade=t=out:st=%.3f:d=0.3,"+
			"highpass=f=70,equalizer=f=2200:t=q:w=0.8:g=-4,volume=%.1fdB,apad=whole_dur=%.3f[m0];"+
			"[m0][cle]sidechaincompress=threshold=0.03:ratio=2.5:attack=25:release=350[musique];",
			n, fin, max(fin-0.3, 0), niveauMusique+m.Volume, duree)
		pistes = []string{"[voixm]", "[musique]"}
		n++
	}
	for i, b := range d.Bruitages {
		t, ok := instant(l, b.Plan, b.Mot)
		if !ok {
			continue
		}
		t = max(t+b.Decalage, 0)
		entrees = append(entrees, "-i", cheminSon("bruitages", b.Son))
		fmt.Fprintf(&f, "[%d:a]aresample=48000,aformat=channel_layouts=stereo,adelay=delays=%d:all=1,volume=%.1fdB[b%d];",
			n, int(t*1000), niveauBruitages, i)
		pistes = append(pistes, fmt.Sprintf("[b%d]", i))
		n++
	}
	if len(pistes) == 1 {
		return nil, "[voix]anull[a]"
	}
	fmt.Fprintf(&f, "%samix=inputs=%d:normalize=0:duration=first,alimiter=limit=0.8:level=false:attack=2:release=60[a]",
		strings.Join(pistes, ""), len(pistes))
	return entrees, f.String()
}

// ---- ce qu'il apprend ------------------------------------------------------

// Ses goûts appris d'un épisode à l'autre, relus à chaque appel avec ses
// consignes. Le fichier est à lui : il peut corriger ou effacer une ligne.
func cheminAppris() string { return filepath.Join(dossierClaude(), "realisateur-appris.md") }

const enteteAppris = "# Ce que le réalisateur a appris\n\nÉcrit par claude-record à partir de tes réponses et de tes retours. Corrige ou efface librement.\n\n"

func retenir(lecons []string) error {
	var b strings.Builder
	for _, l := range lecons {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			fmt.Fprintf(&b, "- %s (%s)\n", l, time.Now().Format("02/01/2006"))
		}
	}
	if b.Len() == 0 {
		return nil
	}
	avant, err := os.ReadFile(cheminAppris())
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		avant = []byte(enteteAppris)
		if err := os.MkdirAll(filepath.Dir(cheminAppris()), 0o755); err != nil {
			return err
		}
	}
	return ecrire(cheminAppris(), append(avant, b.String()...))
}

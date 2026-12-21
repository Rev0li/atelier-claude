package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	etapeCarnet = iota
	etapeResume
	etapeTournage
	etapeMontage
	etapeFini
)

var nomsEtapes = []string{"Carnet", "Résumé", "Tournage", "Montage", "Validé"}

// Episode est enregistré dans <dossier>/episode.json. Le résumé reste un simple
// fichier resume.md, que l'utilisateur peut modifier avec n'importe quel éditeur.
type Episode struct {
	Dossier    string           `json:"-"`
	Titre      string           `json:"titre"`
	Etape      int              `json:"etape"`
	Historique string           `json:"historique"` // .jsonl de la session suivie
	Positions  map[string]int64 `json:"positions"`
	Carnet     []Idee           `json:"carnet"`
	Discussion []Replique       `json:"discussion"`
	Prises     []Prise          `json:"prises"`
	Captures   []Prise          `json:"captures,omitempty"` // captures d'écran à faire
	Version    int              `json:"version"`
	Bilan      string           `json:"bilan"`    // dernier compte rendu de montage
	Echanges   []Replique       `json:"echanges"` // tous les retours et comptes rendus du montage

	Attente     *Attente `json:"attente,omitempty"`      // montage suspendu à ses réponses
	NoteVisuels string   `json:"note_visuels,omitempty"` // dernière réponse du réalisateur sur les visuels

	IdeesMiniature []IdeeMiniature `json:"idees_miniature,omitempty"`
	ChoixMiniature int             `json:"choix_miniature,omitempty"` // numéro de l'idée retenue ; 0 : pas encore choisie
}

func racine() string { return filepath.Join(maison(), "Videos", "montage") }

func maison() string { h, _ := os.UserHomeDir(); return h }

var horsNom = regexp.MustCompile(`[^a-z0-9]+`)

func nomDossier(titre string) string {
	t := strings.NewReplacer("é", "e", "è", "e", "ê", "e", "à", "a", "â", "a", "ç", "c",
		"î", "i", "ï", "i", "ô", "o", "û", "u", "ù", "u", "œ", "oe").Replace(strings.ToLower(titre))
	t = strings.Trim(horsNom.ReplaceAllString(t, "-"), "-")
	if len(t) > 40 {
		t = strings.Trim(t[:40], "-")
	}
	if t == "" {
		t = "episode"
	}
	return time.Now().Format("2006-01-02") + "-" + t
}

func creerEpisode(titre, historique string) (*Episode, error) {
	base := filepath.Join(racine(), nomDossier(titre))
	dossier := base
	for n := 2; ; n++ {
		if _, err := os.Stat(dossier); os.IsNotExist(err) {
			break
		}
		dossier = fmt.Sprintf("%s-%d", base, n)
	}
	e := &Episode{Dossier: dossier, Titre: titre, Historique: historique, Positions: map[string]int64{}}
	return e, e.preparer()
}

func (e *Episode) preparer() error {
	for _, d := range []string{"images", "prises", "photos", "montage"} {
		if err := os.MkdirAll(filepath.Join(e.Dossier, d), 0o755); err != nil {
			return err
		}
	}
	return e.sauver()
}

// listerEpisodes rend les épisodes, le plus récent d'abord. Un dossier qui n'a
// qu'un résumé est repris à l'étape tournage.
func listerEpisodes() []*Episode { return listerEpisodesDans(racine()) }

func listerEpisodesDans(racine string) []*Episode {
	dossiers, _ := os.ReadDir(racine)
	var res []*Episode
	for _, d := range dossiers {
		dossier := filepath.Join(racine, d.Name())
		e := &Episode{Dossier: dossier, Titre: d.Name(), Etape: etapeTournage}
		brut, err := os.ReadFile(filepath.Join(dossier, "episode.json"))
		if err == nil {
			if json.Unmarshal(brut, e) != nil {
				continue
			}
		} else if _, err := os.Stat(e.cheminResume()); err != nil {
			continue
		}
		if e.Positions == nil {
			e.Positions = map[string]int64{}
		}
		e.Etape = min(max(e.Etape, 0), etapeFini)
		res = append(res, e)
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].modifie().After(res[j].modifie()) })
	return res
}

// jeter met tout le dossier à la corbeille du bureau : il reste récupérable.
func (e *Episode) jeter() error {
	if out, err := exec.Command("gio", "trash", e.Dossier).CombinedOutput(); err != nil {
		return fmt.Errorf("suppression impossible : %s", tronquer(string(out)+" "+err.Error(), 160))
	}
	return nil
}

func (e *Episode) modifie() time.Time {
	var t time.Time
	for _, f := range []string{"episode.json", filepath.Base(e.cheminResume())} {
		if s, err := os.Stat(filepath.Join(e.Dossier, f)); err == nil && s.ModTime().After(t) {
			t = s.ModTime()
		}
	}
	return t
}

func ecrire(chemin string, contenu []byte) error {
	if err := os.WriteFile(chemin+".tmp", contenu, 0o644); err != nil {
		return err
	}
	return os.Rename(chemin+".tmp", chemin)
}

func (e *Episode) sauver() error {
	brut, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	if err := ecrire(filepath.Join(e.Dossier, "episode.json"), brut); err != nil {
		return err
	}
	if len(e.Carnet) == 0 {
		return nil
	}
	return ecrire(filepath.Join(e.Dossier, "carnet.md"), []byte("# Carnet : "+e.Titre+"\n\n"+e.carnetMarkdown()))
}

// cheminResume : les premiers épisodes avaient un script.md, on continue avec.
func (e *Episode) cheminResume() string {
	resume := filepath.Join(e.Dossier, "resume.md")
	ancien := filepath.Join(e.Dossier, "script.md")
	if _, err := os.Stat(resume); err != nil {
		if _, err := os.Stat(ancien); err == nil {
			return ancien
		}
	}
	return resume
}

func (e *Episode) resume() string {
	b, _ := os.ReadFile(e.cheminResume())
	return string(b)
}

func (e *Episode) carnetMarkdown() string {
	var b strings.Builder
	for _, i := range e.Carnet {
		fmt.Fprintf(&b, "## %s (%s)\n", i.Titre, i.Heure)
		for _, l := range [][2]string{{"", i.Quoi}, {"Pourquoi : ", i.Pourquoi}, {"Question : ", i.Question},
			{"Image : ", i.Image}, {"Capture : ", i.Fichier}} {
			if l[1] != "" {
				b.WriteString("- " + l[0] + l[1] + "\n")
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (e *Episode) fichiers(sous string) []string {
	l, _ := os.ReadDir(filepath.Join(e.Dossier, sous))
	var res []string
	for _, f := range l {
		if !f.IsDir() && !strings.HasPrefix(f.Name(), ".") {
			res = append(res, f.Name())
		}
	}
	return res
}

// prisePrete cherche un fichier de prises/ qui porte le nom demandé, quelle que
// soit l'extension.
func (e *Episode) prisePrete(p Prise) string {
	for _, f := range e.fichiers("prises") {
		if strings.EqualFold(strings.TrimSuffix(f, filepath.Ext(f)), p.Nom) {
			return f
		}
	}
	return ""
}

func (e *Episode) video() string {
	return filepath.Join(e.Dossier, "montage", fmt.Sprintf("v%d.mp4", e.Version))
}

func tronquer(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + " […]"
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Session struct {
	PID        int    `json:"pid"`
	ID         string `json:"sessionId"`
	Cwd        string `json:"cwd"`
	Titre      string `json:"-"`
	Historique string `json:"-"`
}

func dossierClaude() string { return filepath.Join(maison(), ".claude") }

func sessionsOuvertes() []Session {
	fichiers, _ := filepath.Glob(filepath.Join(dossierClaude(), "sessions", "*.json"))
	var res []Session
	for _, f := range fichiers {
		brut, err := os.ReadFile(f)
		var s Session
		if err != nil || json.Unmarshal(brut, &s) != nil || s.PID == 0 {
			continue
		}
		if _, err := os.Stat(fmt.Sprintf("/proc/%d", s.PID)); err != nil {
			continue
		}
		h, _ := filepath.Glob(filepath.Join(dossierClaude(), "projects", "*", s.ID+".jsonl"))
		if len(h) == 0 {
			continue // session ouverte mais encore vide
		}
		s.Historique, s.Titre = h[0], titreSession(h[0])
		res = append(res, s)
	}
	return res
}

func titreSession(historique string) string {
	titre := "(sans titre)"
	brut, _ := os.ReadFile(historique)
	for _, l := range bytes.Split(brut, []byte("\n")) {
		if !bytes.Contains(l, []byte(`"ai-title"`)) {
			continue
		}
		var e struct{ Type, AiTitle string }
		if json.Unmarshal(l, &e) == nil && e.Type == "ai-title" && e.AiTitle != "" {
			titre = e.AiTitle
		}
	}
	return titre
}

type entree struct {
	Type, Subtype string
	IsSidechain   bool
	IsMeta        bool
	Timestamp     time.Time
	Origin        struct{ Kind string }
	Message       struct{ Content json.RawMessage }
}

type bloc struct {
	Type, Text string
	Content    json.RawMessage
	IsError    bool `json:"is_error"`
}

const tailleLot = 200000 // caractères de résumé envoyés au plus en une fois

// toursEnAttente compte les réponses terminées après position, sans appeler Claude.
func toursEnAttente(historique string, position int64) int {
	f, err := os.Open(historique)
	if err != nil {
		return 0
	}
	defer f.Close()
	if _, err := f.Seek(position, io.SeekStart); err != nil {
		return 0
	}
	brut, _ := io.ReadAll(f)
	return bytes.Count(brut, []byte(`"subtype":"turn_duration"`))
}

// nouveauxTours lit les tours terminés après position. Claude Code écrit une ligne
// « turn_duration » à la fin de chaque réponse. Rend le résumé, le nombre de tours
// et la position à garder une fois le résumé traité.
func nouveauxTours(historique string, position int64) (string, int, int64, error) {
	f, err := os.Open(historique)
	if err != nil {
		return "", 0, position, err
	}
	defer f.Close()
	if _, err := f.Seek(position, io.SeekStart); err != nil {
		return "", 0, position, err
	}
	brut, err := io.ReadAll(f)
	if err != nil {
		return "", 0, position, err
	}
	var total, tour strings.Builder
	var reponse reponseFinale
	n, lu, fini := 0, 0, 0
	for {
		i := bytes.IndexByte(brut[lu:], '\n')
		if i < 0 {
			break
		}
		ligne := brut[lu : lu+i]
		lu += i + 1
		var e entree
		if json.Unmarshal(ligne, &e) != nil {
			continue
		}
		if e.Type == "system" && e.Subtype == "turn_duration" {
			if reponse.texte != "" {
				tour.WriteString("Claude : " + tronquer(partieParlee(reponse.texte), 2500) + "\n")
			}
			reponse = reponseFinale{}
			if tour.Len() > 0 {
				if n > 0 && total.Len()+tour.Len() > tailleLot {
					break // le reste ira dans le lot suivant
				}
				n++
				total.WriteString("=== Échange terminé à " + e.Timestamp.Local().Format("15:04:05") + " ===\n" + tour.String() + "\n")
				tour.Reset()
			}
			fini = lu
			continue
		}
		resumer(&tour, &reponse, e)
	}
	return total.String(), n, position + int64(fini), nil
}

// reponseFinale garde le dernier texte de Claude dans un tour : ce qu'il écrit
// entre deux actions est remplacé par la suite.
type reponseFinale struct {
	texte  string
	perime bool // une action a suivi ce texte
}

func (r *reponseFinale) ajouter(t string) {
	if r.perime {
		*r = reponseFinale{}
	}
	r.texte = strings.TrimSpace(r.texte + "\n" + t)
}

// partieParlee s'arrête au premier « --- » : la suite est un encart technique.
func partieParlee(t string) string {
	if avant, _, ok := strings.Cut(t, "\n---\n"); ok && strings.TrimSpace(avant) != "" {
		return avant
	}
	return t
}

// resumer garde ses messages, les échecs et la réponse finale de Claude.
func resumer(b *strings.Builder, r *reponseFinale, e entree) {
	if e.IsSidechain || e.IsMeta || (e.Type != "user" && e.Type != "assistant") {
		return
	}
	var blocs []bloc
	var texte string
	if json.Unmarshal(e.Message.Content, &texte) == nil {
		blocs = []bloc{{Type: "text", Text: texte}}
	} else {
		_ = json.Unmarshal(e.Message.Content, &blocs)
	}
	for _, x := range blocs {
		switch {
		case x.Type == "text" && e.Type == "assistant":
			r.ajouter(x.Text)
		case x.Type == "text" && e.Origin.Kind == "human":
			b.WriteString("Lui : " + tronquer(x.Text, 3000) + "\n")
		case x.Type == "tool_use":
			r.perime = true
		case x.Type == "tool_result" && x.IsError:
			b.WriteString("- ÉCHEC : " + tronquer(string(x.Content), 250) + "\n")
		}
	}
}

// ---- captures --------------------------------------------------------------

// guet attend la prochaine capture d'écran de l'utilisateur, faite avec son propre
// raccourci : elle arrive dans le presse-papiers.
type guet struct {
	ep    *Episode
	nom   string // nom voulu, sans extension ; vide : l'heure
	idee  int    // index de l'idée à illustrer, -1 si aucune
	avant []byte // image déjà dans le presse-papiers au départ
	lit   bool   // une lecture est en cours
}

// imageCopiee rend l'image du presse-papiers, ou rien s'il contient autre chose.
func imageCopiee() []byte {
	ctx, fin := context.WithTimeout(context.Background(), 3*time.Second)
	defer fin()
	brut, err := exec.CommandContext(ctx, "wl-paste", "--type", "image/png").Output()
	if err != nil || !bytes.HasPrefix(brut, []byte("\x89PNG")) {
		return nil
	}
	return brut
}

// regarder range l'image si elle est nouvelle, et rend son nom.
func (g *guet) regarder() (string, error) {
	brut := imageCopiee()
	if brut == nil || bytes.Equal(brut, g.avant) {
		return "", nil
	}
	nom := time.Now().Format("150405") + ".png"
	if g.nom != "" {
		nom = g.nom + ".png"
	}
	return nom, ecrire(filepath.Join(g.ep.Dossier, "images", nom), brut)
}

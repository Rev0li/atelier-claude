package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

func parent(pid int) int {
	brut, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	s := string(brut)
	champs := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	if len(champs) < 2 {
		return 0
	}
	p, _ := strconv.Atoi(champs[1])
	return p
}

// capturer photographie la fenêtre du terminal suivi. Elle refuse si la fenêtre
// n'est pas à l'écran : grim prendrait alors autre chose à sa place.
func capturer(e *Episode) (string, error) {
	pid := 0
	for _, s := range sessionsOuvertes() {
		if s.Historique == e.Historique {
			pid = s.PID
		}
	}
	if pid == 0 {
		return "", fmt.Errorf("la session suivie est fermée")
	}
	var fenetres []struct {
		PID       int
		At, Size  [2]int
		Workspace struct{ ID int }
	}
	var ecrans []struct {
		ActiveWorkspace struct{ ID int }
	}
	for nom, dest := range map[string]any{"clients": &fenetres, "monitors": &ecrans} {
		brut, err := exec.Command("hyprctl", nom, "-j").Output()
		if err != nil || json.Unmarshal(brut, dest) != nil {
			return "", fmt.Errorf("hyprctl ne répond pas")
		}
	}
	visibles := map[int]bool{}
	for _, x := range ecrans {
		visibles[x.ActiveWorkspace.ID] = true
	}
	for p := pid; p > 1; p = parent(p) {
		for _, f := range fenetres {
			if f.PID != p {
				continue
			}
			if !visibles[f.Workspace.ID] {
				return "", fmt.Errorf("le terminal suivi est sur un autre bureau")
			}
			nom := time.Now().Format("150405") + ".png"
			zone := fmt.Sprintf("%d,%d %dx%d", f.At[0], f.At[1], f.Size[0], f.Size[1])
			if out, err := exec.Command("grim", "-g", zone, filepath.Join(e.Dossier, "images", nom)).CombinedOutput(); err != nil {
				return "", fmt.Errorf("grim : %s", tronquer(string(out), 100))
			}
			return nom, nil
		}
	}
	return "", fmt.Errorf("fenêtre du terminal suivi introuvable")
}

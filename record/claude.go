package main

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

//go:embed consignes.md
var consignesGenerales string

// consignes ajoute aux règles de l'outil celles de l'utilisateur : ses objectifs,
// son ton, ses limites. Elles restent chez lui, dans ~/.claude/realisateur.md.
func consignes() string {
	texte := consignesGenerales
	if perso, err := os.ReadFile(filepath.Join(dossierClaude(), "realisateur.md")); err == nil {
		texte += "\n" + string(perso)
	}
	if appris, err := os.ReadFile(cheminAppris()); err == nil {
		texte += "\n\nSES GOÛTS APPRIS au fil des épisodes (ses retours récents l'emportent) :\n" + string(appris)
	}
	return texte
}

// reglages communs : ni plugin (donc pas de lecture vocale par le hook), ni MCP.
func argumentsClaude(systeme string) []string {
	return []string{"-p", "--output-format", "json", "--model", modele_,
		"--setting-sources", "project", "--strict-mcp-config", "--system-prompt", systeme}
}

func lancerClaude(ctx context.Context, dossier, demande string, args []string) (json.RawMessage, string, error) {
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Dir = dossier
	cmd.Stdin = strings.NewReader(demande)
	// Arrêt demandé poliment, pour que claude arrête aussi ses propres commandes.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	var sortie, erreurs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &sortie, &erreurs
	errCmd := cmd.Run()
	var r struct {
		IsError    bool            `json:"is_error"`
		Result     string          `json:"result"`
		Structured json.RawMessage `json:"structured_output"`
	}
	if err := json.Unmarshal(sortie.Bytes(), &r); err != nil {
		if errCmd != nil {
			return nil, "", fmt.Errorf("claude : %v %s", errCmd, tronquer(erreurs.String(), 200))
		}
		return nil, "", fmt.Errorf("réponse de claude illisible")
	}
	if r.IsError || errCmd != nil {
		return nil, "", fmt.Errorf("claude : %s", tronquer(r.Result, 200))
	}
	return r.Structured, r.Result, nil
}

// demander pose une question sans donner aucun outil, et range la réponse dans dest.
func demander(ctx context.Context, dossier, tache, demande, schema string, dest any) error {
	return demanderAvec(ctx, dossier, tache, demande, schema, moyens{}, dest)
}

// moyens est ce que Claude reçoit en plus pour une tâche.
type moyens struct {
	regarder bool   // peut ouvrir les fichiers de l'épisode (Read)
	effort   string // temps de réflexion ; vide : celui du modèle
	session  string // conversation à garder, pour y revenir
	reprise  bool   // la conversation existe déjà
}

func demanderAvec(ctx context.Context, dossier, tache, demande, schema string, a moyens, dest any) error {
	delai, outil := 5*time.Minute, ""
	if a.regarder {
		delai, outil = 20*time.Minute, "Read"
	}
	ctx, fin := context.WithTimeout(ctx, delai)
	defer fin()
	args := append(argumentsClaude(consignes()+"\n"+tache), "--tools", outil, "--json-schema", schema)
	if a.effort != "" {
		args = append(args, "--effort", a.effort)
	}
	switch {
	case a.session == "": // l'assistant ne doit pas apparaître dans /resume
		args = append(args, "--no-session-persistence")
	case a.reprise:
		args = append(args, "--resume", a.session)
	default:
		args = append(args, "--session-id", a.session)
	}
	brut, _, err := lancerClaude(ctx, dossier, demande, args)
	if err != nil {
		return err
	}
	if len(brut) == 0 {
		return fmt.Errorf("claude n'a pas rendu de réponse structurée")
	}
	return json.Unmarshal(brut, dest)
}

func nouvelleSession() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// ---- étape 1 : le carnet ---------------------------------------------------

type Idee struct {
	Heure    string `json:"heure"`
	Titre    string `json:"titre"`
	Quoi     string `json:"quoi"`
	Pourquoi string `json:"pourquoi"`
	Question string `json:"question"`
	Image    string `json:"image"`
	Fichier  string `json:"fichier,omitempty"`
	DeMoi    bool   `json:"de_moi,omitempty"`
}

const tacheCarnet = `ÉTAPE CARNET. Tu remplis ton carnet d'idées, sans écrire de script.
On te donne sa session de travail, une fois terminée : ses messages, les échecs, et la réponse finale de Claude à chaque échange. Lis tout avant de choisir. Relève les moments qui pourraient nourrir la vidéo : un refus, un changement d'avis, un problème qui résiste, une solution, une surprise, une phrase drôle ou sincère, un résultat montrable. Avec le recul, regroupe en une seule idée ce qui raconte la même histoire. Garde les meilleurs, 10 au plus, dans l'ordre de la session ; s'il n'y a rien, rends une liste vide. Ne répète pas une idée déjà dans le carnet.
titre : 2 à 6 mots. quoi : ce qui s'est passé, une phrase. pourquoi : ce qui peut toucher un spectateur, une phrase. question : ce que tu voudras lui demander plus tard sur son ressenti. image : ce qu'on montrerait à l'écran.
heure : celle de l'échange, au format HH:MM.
fichier : il prend lui-même des captures pendant la session, nommées HHMMSS.png d'après l'heure. Si l'une d'elles a été prise au moment de cette idée, son nom exact ; sinon chaîne vide. Une capture ne sert qu'une fois.`

const schemaCarnet = `{"type":"object","additionalProperties":false,"required":["idees"],"properties":{"idees":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["heure","titre","quoi","pourquoi","question","image","fichier"],"properties":{"heure":{"type":"string"},"titre":{"type":"string"},"quoi":{"type":"string"},"pourquoi":{"type":"string"},"question":{"type":"string"},"image":{"type":"string"},"fichier":{"type":"string"}}}}}}`

func chercherIdees(ctx context.Context, e *Episode, tours string) ([]Idee, error) {
	var titres, libres []string
	prises := map[string]bool{"": true}
	for _, i := range e.Carnet {
		titres = append(titres, "- "+i.Titre)
		prises[i.Fichier] = true
	}
	for _, f := range e.fichiers("images") {
		if !prises[f] {
			libres = append(libres, f)
		}
	}
	var r struct{ Idees []Idee }
	err := demander(ctx, e.Dossier, tacheCarnet,
		"DÉJÀ DANS LE CARNET :\n"+strings.Join(titres, "\n")+"\n\nCAPTURES DISPONIBLES :\n"+strings.Join(libres, "\n")+"\n\nSESSION :\n"+tours, schemaCarnet, &r)
	for n := range r.Idees { // une capture inventée ou déjà utilisée est ignorée
		f := r.Idees[n].Fichier
		if prises[f] || !slices.Contains(libres, f) {
			r.Idees[n].Fichier = ""
		}
		prises[f] = true
	}
	return r.Idees, err
}

// ---- étape 2 : la discussion -----------------------------------------------

type Prise struct {
	Nom  string `json:"nom"`
	Quoi string `json:"quoi"`
}

type Replique struct {
	DeMoi bool   `json:"de_moi"`
	Texte string `json:"texte"`
}

type reponseEcriture struct {
	Reponse string
	Script  string
	Prises  []Prise
}

const tacheEcriture = `ÉTAPE ÉCRITURE. Vous construisez le script ensemble, en discutant.
D'abord : résume la journée en deux ou trois phrases, propose deux ou trois angles, dis lequel tu préfères, et pose ta première question (« pourquoi tu fais ça ? » vient avant « que s'est-il passé ? »). Ensuite, une seule question par message. Ses réponses sont la meilleure matière : reprends ses mots. Donne un avis franc, sois chaleureux, jamais flatteur.
reponse : ce que tu lui dis, 80 mots au plus, texte simple sans mise en forme, car c'est lu à voix haute.
script : le script complet en Markdown dès que vous avez un angle et assez de matière, ou s'il le demande ; sinon chaîne vide, ce qui garde le script actuel. Il peut l'avoir modifié à la main : garde ses changements.
UN SEUL sujet par vidéo : une idée qu'on peut dire en une phrase. Le reste attend un autre épisode ; dis-lui ce que tu écartes. Le script vise 35 à 60 secondes, en 3 à 5 scènes. Chaque scène a un titre « ## N. … », le texte, et une ligne « **À l'écran** : ». Seules l'ouverture et la fin s'écrivent mot à mot ; le reste en idées courtes à dire avec ses mots.
Chaque passage en voix off a une image précise qui le montre (capture, écran, objet) : sans image, change le passage ou filme-le face caméra.
prises : une par scène, 20 secondes au plus, donc facile à refaire. Quand tu rends un script, la liste de ce qu'il doit filmer ou enregistrer lui-même (les voix off sont filmées aussi, pour de brefs plans de coupe, mais leur nom contient toujours « voix » ; les captures d'écran manquantes se signalent dans reponse). nom : 01-ouverture, 02-voix-probleme… sans extension. quoi : une phrase de consigne. Sinon liste vide.`

const schemaEcriture = `{"type":"object","additionalProperties":false,"required":["reponse","script","prises"],"properties":{"reponse":{"type":"string"},"script":{"type":"string"},"prises":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["nom","quoi"],"properties":{"nom":{"type":"string"},"quoi":{"type":"string"}}}}}}`

func discuter(ctx context.Context, e *Episode, script string) (reponseEcriture, error) {
	var b strings.Builder
	b.WriteString("CARNET D'IDÉES :\n" + e.carnetMarkdown())
	b.WriteString("\n\nIMAGES DISPONIBLES (avec leur vue, à ouvrir avec Read si tu as besoin de savoir ce qu'elles montrent) :\n" + vues(ctx, e))
	b.WriteString("\n\nSCRIPT ACTUEL :\n" + script + "\n\nDISCUSSION :\n")
	for _, r := range e.Discussion {
		qui := "Toi"
		if r.DeMoi {
			qui = "Lui"
		}
		b.WriteString(qui + " : " + r.Texte + "\n")
	}
	if len(e.Discussion) == 0 {
		b.WriteString("(elle commence : à toi)\n")
	}
	var r reponseEcriture
	err := demanderAvec(ctx, e.Dossier, tacheEcriture, b.String(), schemaEcriture, moyens{regarder: true}, &r)
	return r, err
}

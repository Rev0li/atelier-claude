package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed consignes.md
var consignesGenerales string

// consignes ajoute aux règles de l'outil celles de l'utilisateur : ses objectifs,
// son ton, ses limites. Elles restent chez lui, dans ~/.claude/realisateur.md.
func consignes() string {
	perso, err := os.ReadFile(filepath.Join(dossierClaude(), "realisateur.md"))
	if err != nil {
		return consignesGenerales
	}
	return consignesGenerales + "\n" + string(perso)
}

// reglages communs : ni plugin (donc pas de lecture vocale par le hook), ni MCP,
// ni session enregistrée (l'assistant ne doit pas apparaître dans /resume).
func argumentsClaude(systeme string) []string {
	return []string{"-p", "--output-format", "json", "--model", modele_,
		"--setting-sources", "project", "--strict-mcp-config",
		"--no-session-persistence", "--system-prompt", systeme}
}

func lancerClaude(ctx context.Context, dossier, demande string, args []string) (json.RawMessage, string, error) {
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Dir = dossier
	cmd.Stdin = strings.NewReader(demande)
	// Jamais d'arrière-plan : un ffmpeg oublié écraserait la vidéo après coup.
	cmd.Env = append(os.Environ(), "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1",
		"BASH_DEFAULT_TIMEOUT_MS=300000", "BASH_MAX_TIMEOUT_MS=600000")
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
	ctx, fin := context.WithTimeout(ctx, 4*time.Minute)
	defer fin()
	args := append(argumentsClaude(consignes()+"\n"+tache), "--tools", "", "--json-schema", schema)
	brut, _, err := lancerClaude(ctx, dossier, demande, args)
	if err != nil {
		return err
	}
	if len(brut) == 0 {
		return fmt.Errorf("claude n'a pas rendu de réponse structurée")
	}
	return json.Unmarshal(brut, dest)
}

// ---- étape 1 : le carnet ---------------------------------------------------

type Idee struct {
	Heure    string `json:"heure"`
	Titre    string `json:"titre"`
	Quoi     string `json:"quoi"`
	Pourquoi string `json:"pourquoi"`
	Question string `json:"question"`
	Image    string `json:"image"`
	Capturer bool   `json:"capturer,omitempty"`
	Fichier  string `json:"fichier,omitempty"`
	DeMoi    bool   `json:"de_moi,omitempty"`
}

const tacheCarnet = `ÉTAPE CARNET. Tu observes et tu remplis ton carnet d'idées, sans écrire de script.
On te donne les derniers échanges de sa session de travail. Relève ce qui pourrait nourrir la vidéo : un refus, un changement d'avis, un problème qui résiste, une solution, une surprise, une phrase drôle ou sincère, un résultat montrable. Beaucoup d'échanges ne donnent rien : rends alors une liste vide. Au plus 2 idées par échange ; s'il y a beaucoup d'échanges (rattrapage), couvre toute la période, avec 10 idées au plus. Ne répète pas une idée déjà dans le carnet.
titre : 2 à 6 mots. quoi : ce qui s'est passé, une phrase. pourquoi : ce qui peut toucher un spectateur, une phrase. question : ce que tu voudras lui demander plus tard sur son ressenti. image : ce qu'on montrerait à l'écran.
capturer : true seulement si la fin du DERNIER échange, encore visible dans son terminal, vaut une image. Sinon false.`

const schemaCarnet = `{"type":"object","additionalProperties":false,"required":["idees"],"properties":{"idees":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["titre","quoi","pourquoi","question","image","capturer"],"properties":{"titre":{"type":"string"},"quoi":{"type":"string"},"pourquoi":{"type":"string"},"question":{"type":"string"},"image":{"type":"string"},"capturer":{"type":"boolean"}}}}}}`

func chercherIdees(ctx context.Context, e *Episode, tours string) ([]Idee, error) {
	var titres []string
	for _, i := range e.Carnet {
		titres = append(titres, "- "+i.Titre)
	}
	var r struct{ Idees []Idee }
	err := demander(ctx, e.Dossier, tacheCarnet,
		"DÉJÀ DANS LE CARNET :\n"+strings.Join(titres, "\n")+"\n\nNOUVEAUX ÉCHANGES :\n"+tours, schemaCarnet, &r)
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
Le script vise 60 à 90 secondes, en 3 à 5 scènes. Chaque scène a un titre « ## N. … », le texte, et une ligne « **À l'écran** : ». Seules l'ouverture et la fin s'écrivent mot à mot ; le reste en idées courtes à dire avec ses mots.
prises : quand tu rends un script, la liste de ce qu'il doit filmer ou enregistrer lui-même (caméra ou voix ; les captures d'écran manquantes se signalent dans reponse). nom : 01-ouverture, 02-voix… sans extension. quoi : une phrase de consigne. Sinon liste vide.`

const schemaEcriture = `{"type":"object","additionalProperties":false,"required":["reponse","script","prises"],"properties":{"reponse":{"type":"string"},"script":{"type":"string"},"prises":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["nom","quoi"],"properties":{"nom":{"type":"string"},"quoi":{"type":"string"}}}}}}`

func discuter(ctx context.Context, e *Episode, script string) (reponseEcriture, error) {
	var b strings.Builder
	b.WriteString("CARNET D'IDÉES :\n" + e.carnetMarkdown())
	b.WriteString("\n\nCAPTURES DISPONIBLES :\n" + strings.Join(e.fichiers("images"), "\n"))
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
	err := demander(ctx, e.Dossier, tacheEcriture, b.String(), schemaEcriture, &r)
	return r, err
}

// ---- étape 4 : le montage --------------------------------------------------

const tacheMontage = `ÉTAPE MONTAGE. Tu montes la vidéo avec ffmpeg et ffprobe, dans le dossier de l'épisode.
Lis script.md. Examine avec ffprobe les fichiers de prises/ et les images de images/. Ne modifie jamais ces fichiers : écris seulement dans montage/.
Sortie : 1080x1920, 30 images/s, H.264 yuv420p, AAC, faststart. Suis l'ordre du script ; la voix off commande la durée des images. Les prises .mkv et .wav commencent par 3 à 4 secondes de compte à rebours à couper. Retire les longs silences de début et de fin (silencedetect), égalise le son (loudnorm, -14 LUFS). Encode avec h264_nvenc, sinon libx264. Cadre sans déformer. Une image fixe peut avoir un zoom lent : sans -loop, avec zoompan et d = durée x 30 (avec -loop, zoompan ne finit jamais). Donne toujours une durée de sortie avec -t. Une phrase en anglais a son sous-titre français.
Ne change jamais l'apparence de son visage ou de son corps. S'il manque une image, mets un carton de texte sobre au lieu d'inventer.
Lance une commande simple à la fois (ffmpeg ou ffprobe seul, sans enchaînement ni redirection) : le reste est refusé. Les dossiers existent déjà. Pour un filtre long, écris-le avec Write dans montage/ et utilise -/filter_complex.
À la fin, contrôle la durée, les flux et quelques images extraites, que tu regardes avec Read.
Termine par 60 mots au plus, texte simple : ce que montre cette version, ce qui manque, ce dont tu doutes. Tu ne peux pas écouter le son : dis-le si cela compte.`

func monter(ctx context.Context, e *Episode, version int, retours string) (string, error) {
	ctx, fin := context.WithTimeout(ctx, 30*time.Minute)
	defer fin()
	demande := fmt.Sprintf("Produis montage/v%d.mp4.", version)
	if version > 1 {
		demande += fmt.Sprintf(" Pars de ta version précédente (v%d.mp4 et les fichiers de montage/) et applique ses retours.", version-1)
	}
	if retours != "" {
		demande += "\n\nSES RETOURS :\n" + retours
	}
	args := append(argumentsClaude(consignes()+"\n"+tacheMontage),
		"--permission-mode", "acceptEdits", "--tools", "Bash,Read,Write,Edit,Glob",
		"--allowedTools", "Bash(ffmpeg *)", "Bash(ffprobe *)")
	_, texte, err := lancerClaude(ctx, e.Dossier, demande, args)
	return texte, err
}

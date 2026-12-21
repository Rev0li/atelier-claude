package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Les visuels se préparent au tournage, à côté des prises : Claude dessine les
// animations, et liste les vraies captures que lui seul peut faire.

type Visuel struct {
	Nom         string  `json:"nom"`
	Description string  `json:"description"`
	Voix        string  `json:"voix"`
	Duree       float64 `json:"duree"`
}

type reponseVisuels struct {
	Reponse  string
	Visuels  []Visuel
	Captures []Prise
}

const tacheVisuels = `ÉTAPE VISUELS. Le résumé de sa session est prêt, il va tourner en racontant avec ses propres mots. Tu prépares avec lui ce qu'on verra pendant les passages en voix off.
Ouvre d'abord les vues des images existantes : ne juge jamais une image sur son nom. Lis le résumé point par point, avec les prises prévues. Un passage face caméra, ou déjà couvert par une image existante ou une prise prévue, n'a besoin de rien.
Choisis pour chaque passage qui reste :
- captures : une vraie capture d'écran, quand on parle de son outil ou d'un résultat réel. C'est la meilleure image : ne redessine jamais ce qu'il peut montrer en vrai. nom : court, en minuscules avec des tirets, sans extension. quoi : ce qu'il doit afficher et cadrer, une phrase. Ne redemande pas une capture déjà demandée.
- visuels : une animation que tu fais dessiner, pour une idée qui ne se capture pas. nom : même règle ; reprends le nom d'une animation existante (.html) seulement pour la modifier. description : ce qu'on voit et ce qui bouge, en 2 à 5 phrases précises, en citant au besoin l'image existante à intégrer. voix : ce qu'il dira sans doute à ce moment, en une ou deux phrases ; c'est une estimation. duree : en secondes, de 3 à 10, environ 2,5 mots par seconde. 3 au plus, les plus utiles d'abord.
S'il fait une demande, réponds à celle-là seulement, sans rien ajouter d'autre.
reponse : 50 mots au plus, texte simple. Ce que tu dessines, ce qu'il doit capturer, ou pourquoi rien ne manque.`

const schemaVisuels = `{"type":"object","additionalProperties":false,"required":["reponse","visuels","captures"],"properties":{"reponse":{"type":"string"},"visuels":{"type":"array","maxItems":3,"items":{"type":"object","additionalProperties":false,"required":["nom","description","voix","duree"],"properties":{"nom":{"type":"string"},"description":{"type":"string"},"voix":{"type":"string"},"duree":{"type":"number"}}}},"captures":{"type":"array","maxItems":5,"items":{"type":"object","additionalProperties":false,"required":["nom","quoi"],"properties":{"nom":{"type":"string"},"quoi":{"type":"string"}}}}}}`

func demandeVisuels(ctx context.Context, e *Episode, choisi, demande string) string {
	var b strings.Builder
	b.WriteString("RÉSUMÉ :\n" + e.resume() + "\n\nPRISES PRÉVUES :\n")
	for _, p := range e.Prises {
		b.WriteString("- " + p.Nom + " : " + p.Quoi + "\n")
	}
	legendes := map[string]string{}
	for _, i := range e.Carnet {
		legendes[i.Fichier] = i.Titre + ". " + i.Image
	}
	b.WriteString("\nIMAGES EXISTANTES, avec leur vue à ouvrir avec Read (grille en pixels de l'original) :\n" + vues(ctx, e) + "\n")
	for _, f := range e.fichiers("images") {
		if l := legendes[f]; l != "" {
			b.WriteString("images/" + f + " : " + l + "\n")
		}
	}
	b.WriteString("\nCAPTURES DÉJÀ DEMANDÉES :\n")
	for _, c := range e.Captures {
		b.WriteString("- " + c.Nom + " : " + c.Quoi + "\n")
	}
	if demande != "" {
		if choisi != "" {
			b.WriteString("\nIMAGE QU'IL REGARDE : images/" + choisi + "\n")
		}
		b.WriteString("\nSA DEMANDE :\n" + demande)
	}
	return b.String()
}

// creerVisuels demande ce qui manque, dessine, puis filme un aperçu de chaque
// animation. Un dessin raté n'empêche pas les autres.
func creerVisuels(ctx context.Context, e *Episode, choisi, demande string) (string, []Prise, error) {
	ctx, fin := context.WithTimeout(ctx, 45*time.Minute)
	defer fin()
	var r reponseVisuels
	if err := demanderAvec(ctx, e.Dossier, tacheVisuels, demandeVisuels(ctx, e, choisi, demande), schemaVisuels, moyens{regarder: true, effort: "high"}, &r); err != nil {
		return "", nil, err
	}
	erreurs := make([]error, len(r.Visuels))
	vus := map[string]bool{}
	var groupe sync.WaitGroup
	for n := range r.Visuels {
		v := &r.Visuels[n]
		if !nomIllustration.MatchString(v.Nom) || vus[v.Nom] {
			erreurs[n] = fmt.Errorf("nom « %s » refusé", v.Nom)
			continue
		}
		vus[v.Nom] = true
		v.Duree = min(max(v.Duree, 3), 10)
		groupe.Add(1)
		go func() {
			defer groupe.Done()
			erreurs[n] = dessiner(ctx, e, Illustration{v.Nom, v.Description}, voixEstimee(v.Voix, v.Duree), v.Duree)
		}()
	}
	groupe.Wait()
	for n, v := range r.Visuels { // un à la fois : filmer occupe déjà toute la machine
		if erreurs[n] == nil {
			_, erreurs[n] = apercu(ctx, e, v.Nom+".html", v.Duree)
		}
		if erreurs[n] != nil {
			r.Reponse += "\n\n" + v.Nom + " a échoué : " + tronquer(erreurs[n].Error(), 200)
		}
	}
	var captures []Prise
	for _, c := range r.Captures {
		if nomIllustration.MatchString(c.Nom) {
			captures = append(captures, c)
		}
	}
	return r.Reponse, captures, ctx.Err()
}

// voixEstimee répartit les mots probables sur la durée : la voix n'est pas encore
// enregistrée. Le montage refilme ensuite la page à la vraie durée.
func voixEstimee(texte string, duree float64) string {
	b := strings.Builder{}
	b.WriteString("(instants estimés, la voix n'est pas encore enregistrée : exprime-les en proportion de duree)\n")
	mots := strings.Fields(texte)
	for i, mot := range mots {
		fmt.Fprintf(&b, "%.1f %s\n", float64(i)*duree/float64(len(mots)), mot)
	}
	return b.String()
}

// apercu rend la vidéo d'une animation, refaite seulement si la page a changé.
func apercu(ctx context.Context, e *Episode, fichier string, duree float64) (string, error) {
	page := filepath.Join(e.Dossier, "images", fichier)
	dossier := filepath.Join(e.Dossier, "montage", "apercus")
	video := filepath.Join(dossier, strings.TrimSuffix(fichier, ".html")+".mp4")
	p, err := os.Stat(page)
	if err != nil {
		return "", err
	}
	if v, err := os.Stat(video); err == nil && v.ModTime().After(p.ModTime()) {
		return video, nil
	}
	html, err := os.ReadFile(page)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dossier, 0o755); err != nil {
		return "", err
	}
	tmp := strings.TrimSuffix(video, ".mp4") + ".tmp.mp4"
	defer os.Remove(tmp)
	if err := filmerPage(ctx, e, string(html), tmp, int(duree*ips)); err != nil {
		return "", err
	}
	return video, os.Rename(tmp, video)
}

// ---- la liste du tournage --------------------------------------------------

// ligneTournage est une prise, une capture à faire, un enregistrement d'écran, ou
// une image prête.
type ligneTournage struct {
	prise   *Prise
	capture *Prise
	ecran   string
	image   string
}

func (e *Episode) lignesTournage() []ligneTournage {
	var l []ligneTournage
	for i := range e.Prises {
		l = append(l, ligneTournage{prise: &e.Prises[i]})
	}
	for _, f := range e.fichiers("prises") {
		if estEcran(f) {
			l = append(l, ligneTournage{ecran: f})
		}
	}
	images := e.fichiers("images")
	faites := map[string]bool{}
	for _, f := range images {
		faites[strings.TrimSuffix(f, filepath.Ext(f))] = true
	}
	for i := range e.Captures {
		if !faites[e.Captures[i].Nom] {
			l = append(l, ligneTournage{capture: &e.Captures[i]})
		}
	}
	for _, f := range images {
		l = append(l, ligneTournage{image: f})
	}
	return l
}

// ligneChoisie rend une ligne vide si la liste l'est.
func (m *modele) ligneChoisie() ligneTournage {
	l := m.ep.lignesTournage()
	if len(l) == 0 {
		return ligneTournage{}
	}
	return l[min(m.sel, len(l)-1)] // un fichier a pu disparaître
}

func (m *modele) lancerVisuels(demande string) tea.Cmd {
	e := m.ep
	if m.occupe != "" {
		m.annoncer("Le réalisateur " + m.occupe + ", encore un instant")
		return nil
	}
	if strings.TrimSpace(e.resume()) == "" && demande == "" {
		m.annoncer("✗ Il faut d'abord un résumé, à l'étape Résumé")
		return nil
	}
	choisi := m.ligneChoisie().image
	m.commencer("prépare les visuels")
	copie := *e
	return func() tea.Msg {
		reponse, captures, err := creerVisuels(m.ctx, &copie, choisi, demande)
		return msgVisuels{e, reponse, captures, err}
	}
}

func (m *modele) recevoirVisuels(msg msgVisuels) {
	m.occupe = ""
	if msg.err != nil {
		m.annoncer("✗ Visuels : " + msg.err.Error())
		return
	}
	e := msg.ep
	for _, c := range msg.captures {
		neuve := true
		for _, d := range e.Captures {
			neuve = neuve && d.Nom != c.Nom
		}
		if neuve {
			e.Captures = append(e.Captures, c)
		}
	}
	e.NoteVisuels = msg.reponse
	m.sauver(e)
	m.annoncer("✓ Visuels : le réalisateur t'a répondu")
	m.dire(e, msg.reponse)
}

// voirImage ouvre une image, ou l'aperçu filmé d'une animation.
func (m *modele) voirImage(f string) tea.Cmd {
	if !estAnimation(f) {
		ouvrir(filepath.Join(m.ep.Dossier, "images", f))
		return nil
	}
	m.annoncer("Je prépare l'aperçu…")
	copie := *m.ep
	return func() tea.Msg {
		video, err := apercu(m.ctx, &copie, f, 5)
		return msgApercu{video, err}
	}
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// L'étape Validé : la vidéo, sa description et sa miniature. Ce qui manque est
// préparé dès la validation ; rien n'est publié.

const (
	ligneVideo = iota
	ligneDescription
	ligneMiniature
	ligneIdees // travail seulement : les idées de miniature, sans ligne à l'écran
)

var lignesFini = []string{"Vidéo", "Description", "Miniature"}

func (e *Episode) cheminDescription() string { return filepath.Join(e.Dossier, "description.md") }
func (e *Episode) cheminMiniature() string {
	return filepath.Join(e.Dossier, "montage", "miniature.png")
}

func (e *Episode) pret(ligne int) bool {
	f := map[int]string{ligneVideo: e.video(), ligneDescription: e.cheminDescription(), ligneMiniature: e.cheminMiniature()}[ligne]
	_, err := os.Stat(f)
	return err == nil
}

// garder met de côté l'ancienne version d'un fichier avant de le refaire.
func garder(f string) {
	ext := filepath.Ext(f)
	_ = os.Rename(f, strings.TrimSuffix(f, ext)+"-precedente"+ext)
}

// texteVideo rend ce qu'on entend dans la version validée ; à défaut, tout ce
// qu'il a dit dans ses prises.
func texteVideo(ctx context.Context, e *Episode) string {
	voix, err := transcrire(ctx, e)
	if err != nil {
		return "(transcription impossible)"
	}
	var dit []string
	var d Decoupage
	brut, _ := os.ReadFile(filepath.Join(e.Dossier, "montage", fmt.Sprintf("v%d.json", e.Version)))
	if json.Unmarshal(brut, &d) == nil && verifier(e, voix, d) == nil {
		for _, m := range decouper(e, voix, d) {
			t := m.phrase.texte()
			if estEcran(m.prise) {
				t = "(voix du PC : " + t + ")"
			}
			dit = append(dit, t)
		}
		return strings.Join(dit, " ")
	}
	for _, f := range e.fichiers("prises") {
		for _, p := range voix[f] {
			if !estEcran(f) {
				dit = append(dit, p.texte())
			}
		}
	}
	return "(prises entières, avec les essais ratés)\n" + strings.Join(dit, " ")
}

func contextePublication(ctx context.Context, e *Episode) string {
	return "CE QU'ON ENTEND DANS LA VIDÉO :\n" + texteVideo(ctx, e) + "\n\nRÉSUMÉ DE LA SESSION :\n" + e.resume()
}

// ---- la description --------------------------------------------------------

const tacheDescription = `ÉTAPE DESCRIPTION. La vidéo est validée. Tu écris le texte qui l'accompagne quand il la publie sur les réseaux.
titre : 60 caractères au plus, simple et concret.
description : 2 à 4 phrases courtes, à la première personne, avec ses mots à lui. La première donne envie, car elle est souvent la seule visible. Dis seulement ce que la vidéo raconte. Ni accroche racoleuse, ni émoji, ni tournure de publicité : cela ne doit pas avoir l'air écrit par une IA.
mots_cles : 3 à 5, sans le signe #, sans espace.
La transcription peut contenir des mots mal entendus : corrige-les.`

const schemaDescription = `{"type":"object","additionalProperties":false,"required":["titre","description","mots_cles"],"properties":{"titre":{"type":"string"},"description":{"type":"string"},"mots_cles":{"type":"array","maxItems":5,"items":{"type":"string"}}}}`

func ecrireDescription(ctx context.Context, e *Episode, contexte, retours string) error {
	demande := contexte
	if avant, err := os.ReadFile(e.cheminDescription()); err == nil {
		demande += "\n\nDESCRIPTION ACTUELLE, qu'il a pu modifier à la main :\n" + string(avant)
	}
	if retours != "" {
		demande += "\n\nCE QU'IL VEUT CHANGER, et rien d'autre :\n" + retours
	}
	var r struct {
		Titre, Description string
		MotsCles           []string `json:"mots_cles"`
	}
	if err := demander(ctx, e.Dossier, tacheDescription, demande, schemaDescription, &r); err != nil {
		return err
	}
	texte := strings.TrimSpace(r.Titre) + "\n\n" + strings.TrimSpace(r.Description) + "\n"
	for i, m := range r.MotsCles {
		texte += map[bool]string{true: "\n", false: " "}[i == 0] + "#" + strings.TrimLeft(m, "#")
	}
	garder(e.cheminDescription())
	return ecrire(e.cheminDescription(), []byte(strings.TrimSpace(texte)+"\n"))
}

// ---- la miniature ----------------------------------------------------------

type IdeeMiniature struct {
	Titre  string   `json:"titre"`
	Image  string   `json:"image"`
	Photos []string `json:"photos"`
}

type phaseMiniature int

const (
	sansIdee phaseMiniature = iota
	aChoisir
	aDessiner // idée choisie : il peut ajouter ses photos
	dessinee
)

func (e *Episode) phaseMiniature() phaseMiniature {
	switch {
	case e.ChoixMiniature == 0 && len(e.IdeesMiniature) > 0:
		return aChoisir
	case e.pret(ligneMiniature):
		return dessinee
	case e.ChoixMiniature > 0 && e.ChoixMiniature <= len(e.IdeesMiniature):
		return aDessiner
	}
	return sansIdee
}

const tacheIdees = `ÉTAPE MINIATURE, les idées. La vidéo est validée. Tu proposes trois idées d'image de couverture ; il en choisira une, puis tu la dessineras.
Ouvre avec Read les vues des images qui pourraient servir.
Trois idées vraiment différentes, par les mots et par l'image, ta préférée en premier. Une au moins sans son visage, une au moins avec.
titre : les mots affichés, 3 à 9, à lui, sincères et vrais, sans accroche racoleuse.
image : ce qu'on voit, en une ou deux phrases courtes et concrètes, qu'il puisse se représenter.
photos : 0 à 2 photos qu'il ferait lui-même et qui rendraient l'idée meilleure (son visage avec telle expression, un objet, son écran). Une phrase courte chacune : le sujet, l'expression, le cadrage. Liste vide si tu peux tout dessiner. Ne demande rien qui montre une information privée.`

const schemaIdees = `{"type":"object","additionalProperties":false,"required":["idees"],"properties":{"idees":{"type":"array","minItems":3,"maxItems":3,"items":{"type":"object","additionalProperties":false,"required":["titre","image","photos"],"properties":{"titre":{"type":"string"},"image":{"type":"string"},"photos":{"type":"array","maxItems":2,"items":{"type":"string"}}}}}}}`

func proposerIdees(ctx context.Context, e *Episode, contexte, retours string) error {
	demande := contexte + "\n\nIMAGES DISPONIBLES, avec leur vue :\n" + vues(ctx, e)
	if len(e.IdeesMiniature) > 0 {
		avant, _ := json.Marshal(e.IdeesMiniature)
		demande += "\n\nIDÉES DÉJÀ PROPOSÉES, à ne pas répéter sauf s'il le demande :\n" + string(avant)
	}
	if retours != "" {
		demande += "\n\nCE QU'IL VEUT :\n" + retours
	}
	var r struct{ Idees []IdeeMiniature }
	if err := demanderAvec(ctx, e.Dossier, tacheIdees, demande, schemaIdees, moyens{regarder: true}, &r); err != nil {
		return err
	}
	if len(r.Idees) == 0 {
		return fmt.Errorf("aucune idée rendue")
	}
	e.IdeesMiniature, e.ChoixMiniature = r.Idees, 0
	return nil
}

const tacheVisage = `ÉTAPE MINIATURE, choix du visage. Il a choisi l'idée ; tu prépares le dessin.
Si l'idée se passe de son visage, rends visage vide, sans rien ouvrir. S'il a déposé une photo de lui (SES PHOTOS), prends-la : visage est alors son chemin exact. Sinon, cherche dans ses prises :
Ouvre avec Read chaque planche : des instants numérotés de ses prises. Choisis celui où son expression accroche le plus et va avec le sujet (sourire, clin d'œil, surprise, doute), net. Avant de répondre, ouvre en grand (montage/visages/, avec le nom du fichier) tes trois ou quatre meilleurs instants, de prises différentes, et compare : écarte les yeux mi-clos, le regard vide, la bouche en plein mot et le flou de mouvement.
visage : le nom exact du fichier de cet instant, d'après le modèle donné avec la planche. Vide aussi si aucune prise ne montre son visage.
idee : l'idée choisie, précisée pour le dessin en 2 à 4 phrases, sans en changer les mots ni le principe. Dis où va chacune de ses photos.
S'il demande un changement, garde tout le reste, visage compris.`

const schemaVisage = `{"type":"object","additionalProperties":false,"required":["visage","idee"],"properties":{"visage":{"type":"string"},"idee":{"type":"string"}}}`

const tacheMiniature = `ÉTAPE MINIATURE, dessin. Tu dessines l'image de couverture d'une vidéo verticale, en une page HTML autonome de 1080x1920. Elle est photographiée telle quelle.
Ouvre d'abord avec Read les images que tu vas intégrer. Une image s'insère avec src="{{chemin}}", au chemin exact donné. Rien à charger de l'extérieur, ni animation.
Composition :
- Respecte l'idée choisie. Ses propres photos passent avant tout ce que tu peux dessiner.
- Si l'idée montre son visage : grand, au centre ou un peu plus bas : la tête fait environ la moitié de la largeur. S'il est détouré, une lumière derrière lui, une ombre légère et un fondu vers le fond en bas ; ce qui reste du décor (micro, siège) se cache ou se recadre. Ne déforme pas et ne retouche pas son visage.
- Au-dessus, le titre en très gros : 100 px au moins, sur deux ou trois lignes. La partie forte peut être sur un bandeau de couleur légèrement incliné.
- Sans son visage : un seul grand élément fort, compris d'un coup d'œil.
- Autour, 3 à 6 petits éléments au plus qui racontent le sujet (étiquettes, morceau de capture), sans jamais couvrir ses yeux ni sa bouche.
- Tout reste lisible en tout petit, sur un téléphone. L'essentiel tient entre y=130 et y=1650. Rien ne se chevauche ni ne déborde par accident.
Style : fond #0b0b10, titre blanc en Montserrat 900, bandeau jaune #ffd60a au texte noir, accents rose #ff79c6 et bleu #00bfff, petits textes en "JetBrainsMono Nerd Font", monospace. Ni émoji ni effet de publicité : cela ne doit pas avoir l'air fait par une IA.
html : la page complète.`

const tacheRelectureMiniature = tacheMiniature + `
Voici le rendu de ta page. Ouvre-le avec Read et regarde-le comme quelqu'un qui fait défiler son téléphone. Cherche ce qui se voit : texte coupé ou trop petit, visage caché, mal placé ou coupé, bord de photo visible, chevauchement, vide, idée peu claire. Si tout va bien, rends html vide. Sinon, rends la page complète corrigée.`

const instantsMax = 40

// planchesVisages range des instants de chaque prise filmée dans montage/visages,
// et les montre numérotés sur une planche.
func planchesVisages(ctx context.Context, e *Episode) (string, error) {
	dossier := filepath.Join(e.Dossier, "montage", "visages")
	if err := os.MkdirAll(dossier, 0o755); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, f := range e.fichiers("prises") {
		source := filepath.Join(e.Dossier, "prises", f)
		s, err := os.Stat(source)
		d := dureeVideo(source)
		if !estVideo(f) || estEcran(f) || err != nil || d == 0 {
			continue
		}
		nom := strings.ReplaceAll(strings.TrimSuffix(f, filepath.Ext(f)), "%", "_")
		planche := filepath.Join(dossier, "planche-"+nom+".jpg")
		if v, err := os.Stat(planche); err != nil || !v.ModTime().After(s.ModTime()) {
			anciens, _ := filepath.Glob(filepath.Join(dossier, nom+"-[0-9][0-9].jpg"))
			for _, a := range anciens {
				_ = os.Remove(a)
			}
			instants := filepath.Join(dossier, nom+"-%02d.jpg")
			if _, err := commandeFfmpeg(ctx, "-i", source, "-an", "-vf", fmt.Sprintf("fps=%.5f", min(2, instantsMax/d)),
				"-frames:v", fmt.Sprint(instantsMax), "-q:v", "2", instants); err != nil {
				return "", err
			}
			if _, err := commandeFfmpeg(ctx, "-start_number", "1", "-i", instants, "-vf",
				"scale=300:-2,drawtext=text='%{eif\\:n+1\\:d}':x=6:y=6:fontsize=30:fontcolor=white:box=1:boxcolor=red:boxborderw=4,tile=8x5:padding=4",
				"-frames:v", "1", "-update", "1", "-q:v", "3", planche); err != nil {
				return "", err
			}
		}
		fmt.Fprintf(&b, "montage/visages/planche-%s.jpg : l'instant 7, par exemple, est « %s-07.jpg »\n", nom, nom)
	}
	return b.String(), nil
}

// scriptDetourage tourne sur cette machine : aucune image n'est envoyée.
const scriptDetourage = `import sys
from PIL import Image
from rembg import new_session, remove
im = remove(Image.open(sys.argv[1]), session=new_session("u2net_human_seg"))
im.crop(im.getbbox()).save(sys.argv[2])`

// detourer rend le chemin du visage détouré ; visage est un chemin dans l'épisode. La première fois,
// uv télécharge l'outil et son modèle (quelques centaines de Mo).
func detourer(ctx context.Context, e *Episode, visage string) (string, error) {
	sortie := "montage/visages/detoure-" + filepath.Base(visage) + ".png"
	source := filepath.Join(e.Dossier, visage)
	s, err := os.Stat(source)
	if err != nil {
		return "", err
	}
	if v, err := os.Stat(filepath.Join(e.Dossier, sortie)); err == nil && v.ModTime().After(s.ModTime()) {
		return sortie, nil
	}
	ctx, fin := context.WithTimeout(ctx, 15*time.Minute)
	defer fin()
	out, err := exec.CommandContext(ctx, "uv", "run", "--quiet", "--no-project", "--with", "rembg[cpu]==2.0.94",
		"python", "-I", "-c", scriptDetourage, source, filepath.Join(e.Dossier, sortie)).CombinedOutput()
	if err != nil {
		l := strings.TrimSpace(string(out))
		return "", fmt.Errorf("détourage : %w %s", err, l[max(len(l)-200, 0):])
	}
	return sortie, nil
}

// redresser rend une copie d'une de ses photos, à l'endroit (un téléphone note
// seulement l'orientation) et de taille raisonnable.
func redresser(ctx context.Context, e *Episode, photo string) (string, error) {
	ext := ".jpg"
	if strings.EqualFold(filepath.Ext(photo), ".png") {
		ext = ".png" // peut être déjà détourée
	}
	sortie := "montage/visages/photo-" + strings.NewReplacer("%", "_", "{", "_", "}", "_").Replace(photo) + ext
	_, err := commandeFfmpeg(ctx, "-i", filepath.Join(e.Dossier, "photos", photo), "-map_metadata", "-1", "-vf",
		"scale=w='min(2000,iw)':h='min(2000,ih)':force_original_aspect_ratio=decrease", "-frames:v", "1", "-update", "1", "-q:v", "2", filepath.Join(e.Dossier, sortie))
	return sortie, err
}

func photographierMiniature(ctx context.Context, e *Episode, page, sortie string) error {
	// Même navigateur que les animations, qui attend une fonction dessiner.
	c, err := ouvrirAnimation(ctx, e, page+"<script>function dessiner(){}</script>")
	if err != nil {
		return err
	}
	defer c.fermer()
	brut, err := c.capturer(map[string]any{"format": "png"})
	if err != nil {
		return err
	}
	return ecrire(sortie, brut)
}

func creerMiniature(ctx context.Context, e *Episode, contexte, retours string) error {
	planches, err := planchesVisages(ctx, e)
	if err != nil {
		return err
	}
	source := filepath.Join(e.Dossier, "montage", "miniature.html")
	actuelle, _ := os.ReadFile(source)
	suite := ""
	if n := e.ChoixMiniature; n > 0 && n <= len(e.IdeesMiniature) {
		i := e.IdeesMiniature[n-1]
		suite += "\n\nIDÉE CHOISIE :\nMots affichés : " + i.Titre + "\nImage : " + i.Image
	}
	suite += "\n\nSES PHOTOS, faites pour cette miniature :\n"
	for _, f := range e.fichiers("photos") {
		propre, err := redresser(ctx, e, f)
		l := ""
		if err == nil {
			l, err = vue(ctx, e, propre)
		}
		if err != nil {
			return fmt.Errorf("photo « %s » illisible : dépose-la en JPG ou PNG", f)
		}
		suite += l + "\n"
	}
	if e.pret(ligneMiniature) {
		suite += "\n\nMINIATURE ACTUELLE, à regarder : montage/miniature.png"
	}
	if len(actuelle) > 0 {
		suite += "\n\nSA PAGE :\n" + string(actuelle)
	}
	if retours != "" {
		suite += "\n\nCE QU'IL VEUT CHANGER :\n" + retours
	}
	var choix struct{ Visage, Idee string }
	if err := demanderAvec(ctx, e.Dossier, tacheVisage, contexte+"\n\nPLANCHES :\n"+planches+suite, schemaVisage, moyens{regarder: true}, &choix); err != nil {
		return err
	}
	demande := "IDÉE : " + choix.Idee + "\n\nIMAGES :\n"
	if v := choix.Visage; v != "" {
		v = "montage/visages/" + filepath.Base(v)
		if _, err := os.Stat(filepath.Join(e.Dossier, v)); err != nil {
			return fmt.Errorf("visage « %s » inconnu", v)
		}
		visage, genre := v, "photo entière, à recadrer sur lui"
		if d, err := detourer(ctx, e, v); err == nil { // sinon, la photo telle quelle
			visage, genre = d, "lui, détouré, fond transparent"
		} else if ctx.Err() != nil {
			return err
		}
		l, h := taille(filepath.Join(e.Dossier, visage))
		demande += fmt.Sprintf("%s (%dx%d) : %s\n", visage, l, h, genre)
	}
	for _, f := range e.fichiers("images") {
		if !estAnimation(f) && !estVideo(f) {
			if l, err := vue(ctx, e, "images/"+f); err == nil {
				demande += l + "\n"
			}
		}
	}
	demande += suite

	essai := filepath.Join(e.Dossier, "montage", ".miniature.png")
	defer os.Remove(essai)
	var page struct{ Html string }
	bonne := ""
	for n := 0; bonne == ""; n++ {
		page.Html = ""
		if err := demanderAvec(ctx, e.Dossier, tacheMiniature, demande, schemaIllustration, moyens{regarder: true, effort: "high"}, &page); err != nil {
			return err
		}
		if err := photographierMiniature(ctx, e, page.Html, essai); err == nil {
			bonne = page.Html
		} else if n == 1 || ctx.Err() != nil {
			return err
		} else {
			demande += "\n\nTA PAGE :\n" + page.Html + "\n\nELLE NE MARCHE PAS : " + err.Error()
		}
	}
	for range 2 { // deux relectures au plus ; une relecture ratée garde la page qui marche
		page.Html = ""
		err := demanderAvec(ctx, e.Dossier, tacheRelectureMiniature, demande+"\n\nTA PAGE :\n"+bonne+"\n\nRENDU À REGARDER : montage/.miniature.png", schemaIllustration, moyens{regarder: true, effort: "high"}, &page)
		if err != nil || page.Html == "" || photographierMiniature(ctx, e, page.Html, essai) != nil {
			break
		}
		bonne = page.Html
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	garder(e.cheminMiniature())
	if err := os.Rename(essai, e.cheminMiniature()); err != nil {
		return err
	}
	return ecrire(source, []byte(bonne))
}

// preparer fait les lignes demandées en même temps. L'échec de l'une n'empêche
// pas l'autre : chacune est écrite dès qu'elle est prête.
func preparer(ctx context.Context, e *Episode, retours string, lignes []int) error {
	ctx, fin := context.WithTimeout(ctx, 45*time.Minute)
	defer fin()
	contexte := contextePublication(ctx, e)
	erreurs := make([]error, len(lignes))
	var groupe sync.WaitGroup
	for i, l := range lignes {
		groupe.Add(1)
		go func() {
			defer groupe.Done()
			faire, nom := ecrireDescription, "Description"
			switch l {
			case ligneMiniature:
				faire, nom = creerMiniature, "Miniature"
			case ligneIdees:
				faire, nom = proposerIdees, "Idées de miniature"
			}
			if err := faire(ctx, e, contexte, retours); err != nil {
				erreurs[i] = fmt.Errorf("%s : %w", nom, err)
			}
		}()
	}
	groupe.Wait()
	return errors.Join(erreurs...)
}

// ---- l'écran ---------------------------------------------------------------

type msgPublication struct {
	ep    *Episode
	idees []IdeeMiniature // nouvelles propositions, nil sinon
	err   error
}

// preparerPublication lance ce qui manque, sans refaire ce qui existe.
func (m *modele) preparerPublication() tea.Cmd {
	var manque []int
	for _, l := range []int{ligneDescription, ligneMiniature} {
		if !m.ep.pret(l) && (l != ligneMiniature || m.ep.phaseMiniature() == sansIdee) {
			manque = append(manque, l)
		}
	}
	if len(manque) == 0 {
		return nil
	}
	return m.publier("", manque...)
}

// lancerIdees demande des idées même si une miniature existe déjà.
func (m *modele) lancerIdees() tea.Cmd { return m.publier("", ligneIdees) }

func (m *modele) publier(retours string, lignes ...int) tea.Cmd {
	if m.occupe != "" {
		m.annoncer("Le réalisateur " + m.occupe + ", encore un instant")
		return nil
	}
	e := m.ep
	p := e.phaseMiniature()
	idees := false
	var quoi []string
	for i, l := range lignes {
		if l == ligneMiniature && (p == sansIdee || p == aChoisir) {
			lignes[i], l = ligneIdees, ligneIdees
		}
		if l == ligneIdees {
			idees = true
			quoi = append(quoi, "trois idées de miniature")
		} else {
			quoi = append(quoi, "la "+strings.ToLower(lignesFini[l]))
		}
	}
	m.commencer("prépare " + strings.Join(quoi, " et "))
	copie := *e
	return func() tea.Msg {
		err := preparer(m.ctx, &copie, retours, lignes)
		if !idees {
			return msgPublication{e, nil, err}
		}
		return msgPublication{e, copie.IdeesMiniature, err}
	}
}

func (m *modele) recevoirPublication(msg msgPublication) {
	fait := strings.TrimPrefix(m.occupe, "prépare ")
	m.occupe = ""
	if len(msg.idees) > 0 { // même si la description a échoué
		msg.ep.IdeesMiniature, msg.ep.ChoixMiniature = msg.idees, 0
		m.sauver(msg.ep)
	}
	if msg.err != nil {
		m.annoncer("✗ " + msg.err.Error())
		return
	}
	m.annoncer("✓ C'est prêt : " + fait)
	m.dire(msg.ep, "C'est prêt : "+fait+".")
}

func (m *modele) toucheFini(t string) tea.Cmd {
	e := m.ep
	if t == "o" {
		ouvrir(filepath.Join(e.Dossier, "montage"))
		return nil
	}
	if m.sel == ligneVideo {
		if t == "enter" {
			ouvrir(e.video())
		}
		return nil
	}
	if m.sel == ligneMiniature {
		return m.toucheMiniature(t)
	}
	if !e.pret(m.sel) {
		if t == "enter" {
			return m.publier("", m.sel)
		}
		return nil
	}
	switch {
	case t == "r" && m.occupe != "":
		m.annoncer("Le réalisateur " + m.occupe + ", encore un instant")
	case t == "r":
		return m.ouvrirSaisie("À changer dans la " + strings.ToLower(lignesFini[m.sel]) + " : ")
	case t == "e":
		return m.editer(e.cheminDescription())
	case t == "enter":
		brut, err := os.ReadFile(e.cheminDescription())
		if err == nil {
			cmd := exec.Command("wl-copy")
			cmd.Stdin = strings.NewReader(strings.TrimSpace(string(brut)))
			err = cmd.Run()
		}
		if err != nil {
			m.annoncer("✗ Copie impossible : " + err.Error())
			return nil
		}
		m.annoncer("✓ Description copiée")
	}
	return nil
}

func (m *modele) toucheMiniature(t string) tea.Cmd {
	e := m.ep
	p := e.phaseMiniature()
	if t == "p" && (p == aDessiner || p == dessinee) {
		ouvrir(filepath.Join(e.Dossier, "photos"))
		return nil
	}
	if t == "enter" && p == dessinee {
		ouvrir(e.cheminMiniature())
		return nil
	}
	if m.occupe != "" { // le dessin en cours s'appuie sur l'idée choisie
		m.annoncer("Le réalisateur " + m.occupe + ", encore un instant")
		return nil
	}
	switch p {
	case sansIdee:
		if t == "enter" {
			return m.publier("", ligneMiniature)
		}
	case aChoisir:
		switch {
		case len(t) == 1 && t[0] >= '1' && int(t[0]-'0') <= len(e.IdeesMiniature):
			garder(e.cheminMiniature())
			garder(filepath.Join(e.Dossier, "montage", "miniature.html"))
			e.ChoixMiniature = int(t[0] - '0')
			m.defileD = 0
			m.sauver(e)
		case t == "r":
			return m.ouvrirSaisie("D'autres idées, plutôt : ")
		case t == "enter" && e.pret(ligneMiniature):
			e.IdeesMiniature = nil
			m.sauver(e)
		}
	case aDessiner, dessinee:
		switch {
		case t == "enter":
			return m.publier("", ligneMiniature)
		case t == "r" && p == dessinee:
			return m.ouvrirSaisie("À changer dans la miniature : ")
		case t == "i" && len(e.IdeesMiniature) == 0:
			return m.lancerIdees()
		case t == "i":
			e.ChoixMiniature = 0
			m.sauver(e)
		}
	}
	return nil
}

func (m *modele) boutonsMiniature() []bouton {
	switch m.ep.phaseMiniature() {
	case aChoisir:
		var l []bouton
		for i := range m.ep.IdeesMiniature {
			l = append(l, bouton{fmt.Sprintf("Idée %d", i+1), fmt.Sprint(i + 1), true})
		}
		l = append(l, bouton{"D'autres idées", "r", false})
		if m.ep.pret(ligneMiniature) {
			l = append(l, bouton{"Garder l'actuelle", "enter", false})
		}
		return l
	case aDessiner:
		return []bouton{{"Dessiner", "enter", true}, {"Ajouter mes photos", "p", false}, {"Revoir les idées", "i", false}}
	case dessinee:
		return []bouton{{"Regarder", "enter", true}, {"Demander un changement", "r", false}, {"Ajouter mes photos", "p", false}, {"Autre idée", "i", false}}
	}
	return []bouton{{"Proposer trois idées", "enter", true}}
}

func (m *modele) texteMiniature() string {
	e := m.ep
	var b strings.Builder
	idee := func(i IdeeMiniature) {
		b.WriteString("« " + i.Titre + " »\n" + i.Image + "\n")
	}
	switch e.phaseMiniature() {
	case aChoisir:
		b.WriteString(styleDiscret.Render("Choisis une idée. Rien n'est encore dessiné.") + "\n")
		for n, i := range e.IdeesMiniature {
			b.WriteString("\n" + styleTitre.Render(fmt.Sprintf("Idée %d", n+1)) + "\n")
			idee(i)
			photo := "aucune photo à faire"
			if len(i.Photos) > 0 {
				photo = "photo possible : " + strings.Join(i.Photos, " ; ")
			}
			b.WriteString(styleDiscret.Render(photo) + "\n")
		}
	case aDessiner:
		i := e.IdeesMiniature[e.ChoixMiniature-1]
		idee(i)
		if len(i.Photos) > 0 {
			b.WriteString("\n" + styleTitre.Render("Photos que tu peux faire") + "\n- " + strings.Join(i.Photos, "\n- ") + "\n")
		}
		b.WriteString("\n" + m.photosDeposees() + "\n\n" + styleDiscret.Render("Sans photo de toi, je prends ton visage dans tes prises si l'idée en a besoin. Je dessine tout le reste."))
	case dessinee:
		b.WriteString(e.cheminMiniature() + "\n\n" + m.photosDeposees())
	default:
		b.WriteString(styleAttente.Render("○ pas encore d'idées"))
	}
	return b.String()
}

func (m *modele) photosDeposees() string {
	l := m.ep.fichiers("photos")
	if len(l) == 0 {
		return styleAttente.Render("○ aucune photo déposée")
	}
	return styleOK.Render("✓ tes photos : " + strings.Join(l, ", "))
}

func (m *modele) boutonsFini() []bouton {
	fin := []bouton{{"Ouvrir le dossier", "o", false}, {"Accueil", "esc", false}}
	switch {
	case m.sel == ligneVideo:
		return append([]bouton{{"Regarder", "enter", true}}, fin...)
	case m.sel == ligneMiniature:
		return append(m.boutonsMiniature(), fin...)
	case !m.ep.pret(m.sel):
		return append([]bouton{{"Créer", "enter", true}}, fin...)
	}
	return append([]bouton{{"Copier", "enter", true}, {"Modifier", "e", false}, {"Demander un changement", "r", false}}, fin...)
}

func (m *modele) corpsFini(l, h int) string {
	e, g := m.ep, m.largeurGauche()
	var lignes []string
	for i, nom := range lignesFini {
		lignes = append(lignes, map[bool]string{true: "✓ ", false: "○ "}[e.pret(i)]+nom)
	}
	t := styleNom.Render(lignesFini[m.sel]) + "\n\n"
	switch {
	case m.sel == ligneVideo:
		t += styleOK.Render("✓ Vidéo validée") + "\n" + e.video() + "\n\n" + styleDiscret.Render("Rien n'est publié : c'est toi qui la mets en ligne.")
	case strings.HasPrefix(m.occupe, "prépare") && strings.Contains(m.occupe, strings.ToLower(lignesFini[m.sel])):
		t += styleAttente.Render("○ en préparation, tu peux faire autre chose")
	case m.sel == ligneMiniature:
		t += m.texteMiniature()
	case !e.pret(m.sel):
		t += styleAttente.Render("○ pas encore faite")
	default:
		brut, _ := os.ReadFile(e.cheminDescription())
		t += string(brut)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, m.liste(lignes, g), cadre(t, l-g, h, m.defileD, false))
}

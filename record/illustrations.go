package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Une illustration est une petite page HTML écrite par Claude, rangée dans
// images/ et redessinée à chaque montage à la durée exacte du plan.

type Illustration struct {
	Nom         string `json:"nom"`
	Description string `json:"description"`
}

const tacheIllustration = `ÉTAPE ILLUSTRATION. Tu dessines une animation pour une vidéo verticale, en une page HTML autonome.
Avant de coder, ouvre avec Read la vue de chaque image que tu vas intégrer : sa grille donne les positions en pixels de l'original. Calcule tes cadrages et tes cadres à partir de ces positions, jamais au hasard.
Contrat technique :
- La page fait 1080x1920. Elle définit dessiner(t, duree), appelée pour chaque image avec t en secondes, de 0 à duree. Tout l'affichage dépend seulement de t : ni animation ou transition CSS, ni setTimeout, ni requestAnimationFrame, ni hasard. La même valeur de t donne toujours la même image.
- Rien à charger de l'extérieur. Une image existante s'insère avec src="{{images/nom.png}}" (chemin exact de la liste) ; ses dimensions sont données.
- Cale les moments forts sur les instants donnés pour chaque mot de la voix. duree peut changer un peu : exprime les instants en proportion de duree quand c'est possible.
Mise en page :
- Tout le contenu utile entre y=230 et y=1300 et entre x=50 et x=1030 : le bas est aux sous-titres, le haut au titre. Le fond couvre toute la page.
- Rien ne se chevauche ni ne déborde par accident. Peu d'éléments, grands, lisibles sur un téléphone : 34 px au moins pour un texte qui doit se lire. N'écris pas les sous-titres.
- Une capture doit être cadrée sur la partie dont on parle, assez grande pour être lue, et jamais coupée au milieu d'un mot. Un cadre ou une flèche tombe exactement sur ce qu'il désigne.
- Commence par un état déjà lisible dès t=0, puis un mouvement continu avec des départs et arrivées doux. Une seule idée claire, compréhensible sans le son.
Style de la vidéo : fond #14151c, cadres fins #575d78 à coins arrondis, texte #e6e8ef en "JetBrainsMono Nerd Font", monospace ; rose #ff87d7 pour l'onglet ou le bouton actif (texte noir) ; bleu #00afff pour les titres ; gris #808080 ; vert #00d787 ; rouge #e5484d pour un refus. Grands titres en Montserrat gras.
claude-record est une interface de terminal : en-tête « 🎬 claude-record », onglets « 1 Carnet  2 Résumé  3 Tournage  4 Montage  5 Validé », un cadre, et en bas une rangée de boutons rectangulaires sur fond #3a3a3a comme « Capture [c] ».
html : la page complète.`

const schemaIllustration = `{"type":"object","additionalProperties":false,"required":["html"],"properties":{"html":{"type":"string"}}}`

const tacheRelecture = tacheIllustration + `
Avec Read, regarde la planche indiquée : six instants de ton animation, dans l'ordre, de gauche à droite. Regarde-la comme un spectateur sur son téléphone. Cherche ce qui se voit : capture trop petite ou mal cadrée, cadre à côté de sa cible, zone floutée mise en avant, textes coupés, chevauchements, éléments hors cadre, vides, animation sans effet, idée peu claire. Si tout va bien, rends html vide. Sinon rends la page complète corrigée.`

var nomIllustration = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,50}$`)

func estAnimation(f string) bool { return strings.HasSuffix(f, ".html") }

var appelImage = regexp.MustCompile(`\{\{((?:images|montage/visages)/[^{}/]+)\}\}`)

// integrer remplace les {{images/…}} par les images elles-mêmes.
func integrer(e *Episode, html string) (string, error) {
	var err error
	res := appelImage.ReplaceAllStringFunc(html, func(s string) string {
		chemin := appelImage.FindStringSubmatch(s)[1]
		brut, e2 := os.ReadFile(filepath.Join(e.Dossier, chemin))
		if e2 != nil {
			err = fmt.Errorf("image %s introuvable", chemin)
			return ""
		}
		genre := strings.TrimPrefix(strings.ToLower(filepath.Ext(chemin)), ".")
		if genre == "jpg" {
			genre = "jpeg"
		}
		return "data:image/" + genre + ";base64," + base64.StdEncoding.EncodeToString(brut)
	})
	return res, err
}

// filmerPage rend toute l'animation en vidéo.
func filmerPage(ctx context.Context, e *Episode, html, sortie string, images int) error {
	c, err := ouvrirAnimation(ctx, e, html)
	if err != nil {
		return err
	}
	defer c.fermer()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-y", "-f", "image2pipe", "-c:v", "mjpeg", "-framerate", fmt.Sprint(ips), "-i", "-",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "10", "-vf", "scale=out_range=tv,format=yuv420p", sortie)
	entree, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	duree := float64(images) / ips
	for i := 0; i < images && err == nil; i++ {
		err = c.photographier(entree, float64(i)/ips, duree)
	}
	entree.Close()
	if fin := cmd.Wait(); err == nil && fin != nil {
		err = fmt.Errorf("ffmpeg : %w", fin)
	}
	return err
}

func ouvrirAnimation(ctx context.Context, e *Episode, html string) (*chrome, error) {
	page, err := integrer(e, html)
	if err != nil {
		return nil, err
	}
	c, err := lancerChrome(ctx, 1080, 1920)
	if err != nil {
		return nil, err
	}
	if err := c.ouvrirPage(page); err != nil {
		c.fermer()
		return nil, err
	}
	return c, nil
}

// planche montre six instants côte à côte, pour la relecture.
func planche(ctx context.Context, e *Episode, html, sortie string, duree float64) error {
	c, err := ouvrirAnimation(ctx, e, html)
	if err != nil {
		return err
	}
	defer c.fermer()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-y", "-f", "image2pipe", "-c:v", "mjpeg", "-i", "-",
		"-vf", "scale=600:-1,tile=3x2:padding=12:color=white", "-frames:v", "1", "-update", "1", sortie)
	entree, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	for i := 0; i < 6 && err == nil; i++ {
		err = c.photographier(entree, duree*(float64(i)+0.3)/6, duree)
	}
	entree.Close()
	if fin := cmd.Wait(); err == nil && fin != nil {
		err = fmt.Errorf("ffmpeg : %w", fin)
	}
	return err
}

// dessiner fait écrire la page, la vérifie à l'œil une fois, et la range.
func dessiner(ctx context.Context, e *Episode, i Illustration, voix string, duree float64) error {
	fichier := filepath.Join(e.Dossier, "images", i.Nom+".html")
	var b strings.Builder
	fmt.Fprintf(&b, "À DESSINER : %s\n\nDurée : %.1f secondes.\n\nLA VOIX PENDANT CE PLAN (instant, mot) :\n%s\n\nIMAGES EXISTANTES :\n", i.Description, duree, voix)
	for _, f := range e.fichiers("images") {
		if !estAnimation(f) && !estVideo(f) {
			if l, err := vue(ctx, e, "images/"+f); err == nil {
				b.WriteString(l + "\n")
			}
		}
	}
	if avant, err := os.ReadFile(fichier); err == nil {
		b.WriteString("\nTA PAGE ACTUELLE, à modifier :\n" + string(avant))
	}
	demande := b.String()
	apercu := filepath.Join(e.Dossier, "montage", ".planche-"+i.Nom+".png")
	defer os.Remove(apercu)
	var page struct{ Html string }
	bonne := ""
	for essai := 0; essai < 2 && bonne == ""; essai++ {
		page.Html = ""
		if err := demanderAvec(ctx, e.Dossier, tacheIllustration, demande, schemaIllustration, moyens{regarder: true, effort: "high"}, &page); err != nil {
			return err
		}
		err := planche(ctx, e, page.Html, apercu, duree)
		if err == nil {
			bonne = page.Html
		} else if essai == 1 || ctx.Err() != nil {
			return fmt.Errorf("illustration %s : %w", i.Nom, err)
		} else {
			demande += "\n\nTA PAGE :\n" + page.Html + "\n\nELLE NE MARCHE PAS : " + err.Error()
		}
	}
	for range 2 { // deux relectures au plus
		page.Html = ""
		err := demanderAvec(ctx, e.Dossier, tacheRelecture, demande+"\n\nTA PAGE :\n"+bonne+"\n\nPLANCHE À REGARDER : "+apercu, schemaIllustration, moyens{regarder: true, effort: "high"}, &page)
		// Une relecture ratée ne fait pas perdre la première page, qui marche.
		if err != nil || page.Html == "" || planche(ctx, e, page.Html, apercu, duree) != nil {
			break
		}
		bonne = page.Html
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return ecrire(fichier, []byte(bonne))
}

func dimensions(f string) string {
	out, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=width,height", "-of", "csv=p=0:s=x", f).Output()
	return strings.TrimSpace(string(out))
}

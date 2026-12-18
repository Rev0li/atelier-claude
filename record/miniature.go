package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
)

// La miniature garde toujours la même mise en page, volontairement simple :
// Claude choisit les mots et l'image, jamais le dessin.

type Miniature struct {
	Titre     string `json:"titre"`
	SousTitre string `json:"sous_titre"`
	Image     string `json:"image"`
}

const pageMiniature = `<!DOCTYPE html><meta charset="utf-8"><style>
*{margin:0;box-sizing:border-box}
body{width:1080px;height:1920px;background:#0b0b10;overflow:hidden;font-family:Inter,"Adwaita Sans","Noto Sans",sans-serif;text-align:center;display:flex;flex-direction:column;align-items:center;justify-content:space-between;padding:150px 70px 190px}
h1{width:100%%;color:#fff;font-size:158px;line-height:1.02;font-weight:900;letter-spacing:-.025em}
div{width:700px;max-height:800px;flex-shrink:0;overflow:hidden;border-radius:36px;border:2px solid #3a3a48;box-shadow:0 24px 70px #000}
img{width:100%%;display:block}
p{width:100%%;color:#ffd60a;font-size:80px;line-height:1.12;font-weight:800}
</style><h1>%s</h1>%s<p>%s</p><script>
function dessiner(){
  const b=document.body,h=document.querySelector("h1"),p=document.querySelector("p");
  for(let k=1;k>.4&&(b.scrollHeight>1920||h.scrollWidth>940||p.scrollWidth>940);k-=.04){h.style.fontSize=158*k+"px";p.style.fontSize=80*k+"px"}
}</script>`

const noteMiniature = "\n\nLa miniature est dans le dossier du montage : touche o pour l'ouvrir."

func (m Miniature) vide() bool { return strings.TrimSpace(m.Titre) == "" }

func (e *Episode) cheminMiniature() string {
	return filepath.Join(e.Dossier, "montage", "miniature.png")
}

func verifierMiniature(e *Episode, m Miniature) error {
	if m.vide() || m.Image == "" {
		return nil
	}
	for _, f := range e.fichiers("images") {
		if m.Image == "images/"+f && !estAnimation(f) && !estVideo(f) {
			return nil
		}
	}
	return fmt.Errorf("miniature : « %s » n'est pas une image fixe disponible", m.Image)
}

// dessinerMiniature écrit montage/miniature.png, et ses mots à côté pour
// pouvoir la retoucher au prochain retour.
func dessinerMiniature(ctx context.Context, e *Episode, m Miniature) error {
	image := ""
	if m.Image != "" {
		image = `<div><img src="{{` + m.Image + `}}"></div>`
	}
	c, err := ouvrirAnimation(ctx, e, fmt.Sprintf(pageMiniature, html.EscapeString(m.Titre), image, html.EscapeString(m.SousTitre)))
	if err != nil {
		return err
	}
	defer c.fermer()
	if err := c.js("dessiner()"); err != nil {
		return err
	}
	brut, err := c.capturer(map[string]any{"format": "png"})
	if err != nil {
		return err
	}
	if err := ecrire(e.cheminMiniature(), brut); err != nil {
		return err
	}
	mots, _ := json.MarshalIndent(m, "", "  ")
	return ecrire(filepath.Join(e.Dossier, "montage", "miniature.json"), mots)
}

func miniatureActuelle(e *Episode) string {
	b, _ := os.ReadFile(filepath.Join(e.Dossier, "montage", "miniature.json"))
	return string(b)
}

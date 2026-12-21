package main

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type (
	tickFilm  struct{ f *tournage }
	msgCaptee struct { // une captation vient de s'ouvrir
		f     *tournage
		capt  *captation
		phase phaseFilm
		err   error
	}
	msgPrise struct { // une prise vient de finir
		f     *tournage
		nom   string
		duree time.Duration
		note  string
		err   error
	}
)

func prochainTickFilm(f *tournage) tea.Cmd {
	return tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg { return tickFilm{f} })
}

// filmer ouvre l'écran de cadrage pour la prise choisie.
func (m *modele) filmer() tea.Cmd {
	if m.ecranFilme != nil {
		m.annoncer("✗ L'écran est en cours d'enregistrement : s pour l'arrêter")
		return nil
	}
	if len(m.ep.Prises) == 0 {
		m.annoncer("✗ Demande d'abord la liste des prises au réalisateur, à l'étape Résumé")
		return nil
	}
	p := m.ligneChoisie().prise
	if p == nil {
		m.annoncer("✗ Choisis une prise dans la liste pour filmer")
		return nil
	}
	f, err := nouveauTournage(m.ep, *p)
	if err != nil {
		m.annoncer("✗ " + err.Error())
		return nil
	}
	if f.cam != "" {
		f.apercu = ouvrirApercu(f.port)
	}
	m.film, m.defileD, m.annonce = f, 0, ""
	if f.cam == "" {
		m.annoncer("✗ Webcam introuvable : seule ta voix sera enregistrée")
	}
	return tea.Batch(prochainTickFilm(f), m.changerCaptation(cadrage))
}

// changerCaptation rouvre les appareils, pour cadrer ou pour enregistrer.
func (m *modele) changerCaptation(phase phaseFilm) tea.Cmd {
	f := m.film
	ancienne, cam, args := f.capt, f.cam, f.arguments(phase == enregistrer)
	f.phase = transition
	return func() tea.Msg {
		c, err := relancer(ancienne, cam, args)
		return msgCaptee{f, c, phase, err}
	}
}

// finir arrête la prise et la range. note explique un arrêt non voulu.
func (m *modele) finir(note string) tea.Cmd {
	f := m.film
	f.phase = transition
	duree := f.capt.ecoule() - compteARebours
	return func() tea.Msg {
		f.fermer()
		nom, err := f.ranger()
		return msgPrise{f, nom, duree, note, err}
	}
}

func (m *modele) quitterFilm() tea.Cmd {
	f := m.film
	m.film = nil
	return func() tea.Msg { f.fermer(); return nil }
}

func (m *modele) majFilm(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case msgCaptee:
		if m.film != msg.f { // écran quitté pendant l'ouverture
			return func() tea.Msg { msg.capt.arreter(); return nil }, true
		}
		if msg.err != nil {
			m.annoncer("✗ ffmpeg : " + msg.err.Error())
			return m.quitterFilm(), true
		}
		msg.f.capt, msg.f.phase, msg.f.crete = msg.capt, msg.phase, math.Inf(-1)
		return nil, true
	case msgPrise:
		m.film = nil
		switch {
		case msg.err != nil:
			m.annoncer("✗ " + msg.err.Error() + ". " + msg.note)
		case msg.note != "":
			m.annoncer("✗ " + msg.note + " Ce qui a été filmé est gardé dans " + msg.nom)
		default:
			m.annoncer(fmt.Sprintf("✓ %s, %s : entrée pour revoir, f pour refaire", msg.nom, minutes(msg.duree)))
		}
		return nil, true
	case tickFilm:
		f := msg.f
		if m.film != f {
			return nil, true
		}
		suite := prochainTickFilm(f)
		if f.phase == transition || f.capt == nil {
			return suite, true
		}
		probleme := ""
		if f.capt.terminee() {
			probleme = "La captation s'est arrêtée (" + tronquer(strings.ReplaceAll(f.capt.erreurs.String(), "\n", " "), 160) + ")."
		} else if f.cam != "" {
			if _, err := os.Stat(f.cam); err != nil {
				probleme = "La webcam s'est débranchée."
			}
		}
		if probleme != "" {
			if f.phase == enregistrer {
				return m.finir(probleme), true
			}
			m.annoncer("✗ " + probleme)
			return m.quitterFilm(), true
		}
		if f.capt.ecoule() < 2500*time.Millisecond {
			return suite, true // certaines prises micro claquent à l'allumage
		}
		db := f.capt.db()
		f.crete = math.Max(db, f.crete-2)
		if db > -1 {
			f.sature = time.Now()
		}
		return suite, true
	}
	return nil, false
}

func (m *modele) toucheFilm(t string) tea.Cmd {
	f := m.film
	switch t {
	case "pgup", "up":
		m.defileD = max(m.defileD-3, 0)
		return nil
	case "pgdown", "down":
		m.defileD += 3
		return nil
	}
	switch f.phase {
	case enregistrer:
		switch t {
		case "enter", " ", "esc":
			if f.capt.ecoule() < compteARebours {
				// Arrêt pendant le compte à rebours : rien à garder.
				f.aRanger = false
				cmd := m.quitterFilm()
				fichier := f.provisoire()
				return func() tea.Msg { cmd(); _ = os.Remove(fichier); return nil }
			}
			return m.finir("")
		}
	case cadrage:
		switch t {
		case "esc":
			return m.quitterFilm()
		case "enter", " ":
			if f.reglages.Cacher {
				fermerApercu(f.apercu)
				f.apercu = nil
			}
			f.aRanger = true
			return m.changerCaptation(enregistrer)
		case "m":
			f.micro = (f.micro + 1) % len(f.micros)
			f.reglages.Micro = f.micros[f.micro].Nom
			f.reglages.sauver()
			return m.changerCaptation(cadrage)
		case "+", "-":
			mic := &f.micros[f.micro]
			mic.Volume = min(max(mic.Volume+map[string]int{"+": 3, "-": -3}[t], 0), 100)
			if err := exec.Command("pactl", "set-source-volume", mic.Nom, fmt.Sprintf("%d%%", mic.Volume)).Run(); err != nil {
				m.annoncer("✗ Volume du micro : " + err.Error())
			}
			f.crete, f.sature = math.Inf(-1), time.Time{}
		case "r":
			if f.cam != "" {
				f.reglages.Rotation = map[int]int{0: 90, 90: 270, 270: 0}[f.reglages.Rotation]
				f.reglages.sauver()
				return m.changerCaptation(cadrage)
			}
		case "v":
			if f.cam != "" {
				f.reglages.Cacher = !f.reglages.Cacher
				f.reglages.sauver()
			}
		}
	}
	return nil
}

func (m *modele) boutonsFilm() []bouton {
	f := m.film
	switch f.phase {
	case enregistrer:
		return []bouton{{"Arrêter", "enter", true}}
	case transition:
		return []bouton{{"Un instant…", "", false}}
	}
	res := []bouton{{"Enregistrer", "enter", true}, {"Changer de micro", "m", false}, {"Micro", "-", false}, {"Micro", "+", false}}
	if f.cam != "" {
		voir := "Me voir pendant la prise : oui"
		if f.reglages.Cacher {
			voir = "Me voir pendant la prise : non"
		}
		res = append(res, bouton{voir, "v", false}, bouton{"Tourner l'image", "r", false})
	}
	return append(res, bouton{"Annuler", "esc", false})
}

func minutes(d time.Duration) string {
	s := max(int(d.Seconds()), 0)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// jauge : de -60 dB à 0 dB.
func (f *tournage) jauge(largeur int) string {
	n := int((f.crete + 60) / 60 * float64(largeur))
	n = min(max(n, 0), largeur)
	style, avis := styleOK, "bon niveau"
	switch {
	case math.IsInf(f.crete, -1):
		style, avis = styleDiscret, "le micro s'allume…"
	case time.Since(f.sature) < 2*time.Second:
		style, avis = styleErreur, "trop fort, ça sature : baisse avec -"
	case f.crete < -35:
		style, avis = styleAttente, "faible : parle, ou monte avec +"
	}
	return style.Render(strings.Repeat("█", n)) + styleDiscret.Render(strings.Repeat("░", largeur-n)) + "\n" + style.Render(avis)
}

func (m *modele) corpsFilm(l, h int) string {
	f := m.film
	g := m.largeurGauche()
	var b strings.Builder
	b.WriteString(styleNom.Render(f.prise.Nom) + "\n" + f.prise.Quoi + "\n\n")
	if f.phase == enregistrer {
		gros := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("160")).Padding(0, 2)
		switch ecoule := f.capt.ecoule(); {
		case ecoule == 0:
			b.WriteString(styleAttente.Render("La caméra démarre…"))
		case ecoule < compteARebours:
			b.WriteString(gros.Render(fmt.Sprintf("%d", int((compteARebours-ecoule).Seconds())+1)) + "  prépare-toi")
		default:
			b.WriteString(gros.Render("● "+minutes(ecoule-compteARebours)) + "  parle")
		}
	} else if f.phase == cadrage {
		b.WriteString(styleOK.Render("Rien n'est enregistré pour l'instant."))
	} else {
		b.WriteString(styleAttente.Render("Un instant…"))
	}
	mic := f.micros[f.micro]
	b.WriteString("\n\n" + f.jauge(max(g-8, 10)) + "\n\n" + styleDiscret.Render("Micro") + "\n" + mic.Libel + fmt.Sprintf("  %d %%", mic.Volume))
	if f.cam != "" && f.phase != enregistrer {
		b.WriteString("\n\n" + styleDiscret.Render("Caméra") + "\n" + f.camNom + "\n\n" +
			styleDiscret.Render("L'aperçu montre le cadre vertical du montage, en miroir."))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, cadre(b.String(), g, h, 0, false), cadre(m.ep.resume(), l-g, h, m.defileD, false))
}

// corpsTournage : les prises et les visuels, le détail de la ligne choisie, et le résumé.
func (m *modele) corpsTournage(l, h int) string {
	e, g := m.ep, m.largeurGauche()
	droite := e.resume()
	if e.NoteVisuels != "" {
		droite = styleTitre.Render("Réalisateur") + "\n" + e.NoteVisuels + "\n\n" + droite
	}
	toutes := e.lignesTournage()
	if len(toutes) == 0 {
		return lipgloss.JoinHorizontal(lipgloss.Top, cadre(styleDiscret.Render("Pas de liste de prises. Demande-la au réalisateur, à l'étape Résumé."), g, h, 0, false),
			cadre(droite, l-g, h, m.defileD, false))
	}
	m.sel = min(m.sel, len(toutes)-1)
	var lignes []string
	for _, x := range toutes {
		switch {
		case x.prise != nil && e.prisePrete(*x.prise) != "":
			lignes = append(lignes, "✓ "+x.prise.Nom)
		case x.prise != nil:
			lignes = append(lignes, "○ "+x.prise.Nom)
		case x.capture != nil:
			lignes = append(lignes, "○ capture : "+x.capture.Nom)
		case x.ecran != "":
			lignes = append(lignes, "▶ "+x.ecran)
		default:
			lignes = append(lignes, "▣ "+x.image)
		}
	}
	haut := m.hauteurListe()
	var t string
	switch x := toutes[m.sel]; {
	case x.prise != nil:
		p := *x.prise
		t = styleNom.Render(p.Nom) + "\n" + p.Quoi + "\n\n"
		if f := e.prisePrete(p); f != "" {
			t += styleOK.Render("✓ prises/" + f)
		} else if voixOff(p) {
			t += styleAttente.Render("○ à filmer, voix off") + "\n\n" + styleDiscret.Render("On t'entendra surtout. Ton image sert à de brefs plans de coupe.")
		} else {
			t += styleAttente.Render("○ à filmer")
		}
		t += "\n\n" + styleDiscret.Render("Filme ici, ou dépose un fichier du même nom dans prises/.")
	case x.capture != nil:
		t = styleNom.Render(x.capture.Nom) + "\n" + x.capture.Quoi + "\n\n" + styleAttente.Render("○ capture à faire") +
			"\n\n" + styleDiscret.Render("Appuie sur c, puis fais ta capture d'écran habituelle.")
	case x.ecran != "":
		t = styleNom.Render(x.ecran) + "\n\n" + styleOK.Render("✓ enregistrement d'écran") + "\n\n" +
			styleDiscret.Render("Si on y parle, comme claude-voix, le montage garde cette voix et la sous-titre. Sinon, il s'en sert d'image.")
	default:
		t = styleNom.Render(x.image) + "\n\n" + styleDiscret.Render("Entrée pour regarder, r pour demander un changement.")
	}
	gauche := lipgloss.JoinVertical(lipgloss.Left, m.listeHaute(lignes, g, haut), cadre(t, g, h-haut, 0, false))
	return lipgloss.JoinHorizontal(lipgloss.Top, gauche, cadre(droite, l-g, h, m.defileD, false))
}

// revoir ouvre la prise ou l'image choisie.
func (m *modele) revoir() tea.Cmd {
	x := m.ligneChoisie()
	switch {
	case x.image != "":
		return m.voirImage(x.image)
	case x.ecran != "":
		ouvrir(filepath.Join(m.ep.Dossier, "prises", x.ecran))
	case x.capture != nil:
		m.annoncer("✗ Cette capture n'est pas encore faite : c pour la faire")
	case x.prise != nil:
		f := m.ep.prisePrete(*x.prise)
		if f == "" {
			m.annoncer("✗ Cette prise n'est pas encore faite")
			return nil
		}
		ouvrir(filepath.Join(m.ep.Dossier, "prises", f))
	}
	return nil
}

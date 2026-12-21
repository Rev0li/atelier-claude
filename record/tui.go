package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

type ecran int

const (
	ecranAccueil  ecran = iota // liste des épisodes
	ecranSessions              // choix de la session à suivre
	ecranEpisode
)

type (
	tick     time.Time
	msgIdees struct {
		ep       *Episode
		idees    []Idee
		source   string
		position int64
		err      error
	}
	msgResume struct {
		ep     *Episode
		r      reponseResume
		resume string // résumé envoyé, pour repérer une retouche faite entre-temps
		err    error
	}
	msgCapture struct {
		g   *guet
		nom string // vide : pas encore de nouvelle capture
		err error
	}
	msgMontage struct {
		ep      *Episode
		version int
		texte   string
		attente *Attente
		err     error
	}
	msgVisuels struct {
		ep       *Episode
		reponse  string
		captures []Prise
		err      error
	}
	msgApercu struct {
		video string
		err   error
	}
	msgEdite struct{ err error }
)

type modele struct {
	ctx      context.Context
	annuler  context.CancelFunc
	ecran    ecran
	episodes []*Episode
	sessions []Session
	ep       *Episode
	nouveau  bool // ecranSessions : créer un épisode, ou changer la session suivie
	sel      int
	defile   int // lignes remontées dans la discussion
	defileD  int // lignes descendues dans le panneau de droite

	occupe  string // travail de Claude en cours, vide sinon
	depuis  time.Time
	attente int    // réponses de la session pas encore analysées
	compte  string // ce qui a été compté : fichier, position, taille

	guet *guet     // capture attendue, nil sinon
	film *tournage // prise en train d'être filmée, nil sinon

	ecranFilme *filmEcran // enregistrement de l'écran en cours, nil sinon

	saisie   textinput.Model
	enSaisie bool
	voix     bool

	annonce       string
	annonceJusqua time.Time
	confirme      string // touche à répéter pour confirmer
	largeur       int
	hauteur       int
}

func nouveauModele() *modele {
	ctx, annuler := context.WithCancel(context.Background())
	s := textinput.New()
	s.CharLimit = 4000
	return &modele{ctx: ctx, annuler: annuler, episodes: listerEpisodes(), saisie: s, voix: true, largeur: 100, hauteur: 30}
}

func (m *modele) arreter() {
	m.annuler()
	if m.ecranFilme != nil {
		_ = m.ecranFilme.arreter()
	}
	if f := m.film; f != nil { // fermeture en pleine prise : on garde ce qui est filmé
		f.fermer()
		if f.aRanger {
			_, _ = f.ranger()
		}
	}
}

func prochainTick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tick(t) })
}

func (m *modele) Init() tea.Cmd { return prochainTick() }

func (m *modele) annoncer(t string) { m.annonce, m.annonceJusqua = t, time.Now().Add(8*time.Second) }

func (m *modele) sauver(e *Episode) {
	if err := e.sauver(); err != nil {
		m.annoncer("✗ Enregistrement impossible : " + err.Error())
	}
}

func (m *modele) commencer(quoi string) { m.occupe, m.depuis = quoi, time.Now() }

// ---- travaux en arrière-plan -----------------------------------------------

// compter met à jour le nombre de réponses à analyser. Claude n'est pas appelé.
func (m *modele) compter() {
	if m.ecran != ecranEpisode || m.ep.Etape != etapeCarnet {
		return
	}
	source := m.ep.Historique
	f, err := os.Stat(source)
	if err != nil {
		m.attente, m.compte = 0, ""
		return
	}
	position := m.ep.Positions[source]
	if c := fmt.Sprint(source, position, f.Size()); c != m.compte {
		m.attente, m.compte = toursEnAttente(source, position), c
	}
}

// analyser confie au réalisateur, en un seul appel, tout ce qui n'a pas été lu.
func (m *modele) analyser() tea.Cmd {
	e := m.ep
	if m.occupe != "" {
		m.annoncer("Le réalisateur " + m.occupe + ", encore un instant")
		return nil
	}
	if e.Historique == "" {
		m.annoncer("Aucune session suivie : s pour en choisir une")
		return nil
	}
	source := e.Historique
	tours, n, position, err := nouveauxTours(source, e.Positions[source])
	if err != nil {
		m.annoncer("✗ " + err.Error())
		return nil
	}
	if n == 0 {
		e.Positions[source] = position // des tours vides ne doivent pas rester en attente
		m.sauver(e)
		m.annoncer("Rien de nouveau à analyser")
		return nil
	}
	m.commencer(fmt.Sprintf("analyse %d échange(s)", n))
	copie := *e
	return func() tea.Msg {
		idees, err := chercherIdees(m.ctx, &copie, tours)
		return msgIdees{e, idees, source, position, err}
	}
}

func (m *modele) parler() tea.Cmd {
	e := m.ep
	m.commencer("réfléchit")
	copie := *e
	copie.Discussion = append([]Replique{}, e.Discussion...)
	resume := e.resume()
	return func() tea.Msg {
		r, err := discuter(m.ctx, &copie, resume)
		return msgResume{e, r, resume, err}
	}
}

// guetter attend la prochaine capture de l'utilisateur ; un second appel annule.
func (m *modele) guetter() {
	if m.guet != nil {
		m.guet = nil
		m.annoncer("Capture annulée")
		return
	}
	if _, err := exec.LookPath("wl-paste"); err != nil {
		m.annoncer("✗ wl-paste est introuvable (paquet wl-clipboard)")
		return
	}
	g := &guet{ep: m.ep, idee: -1, avant: imageCopiee()}
	if m.ep.Etape == etapeTournage {
		c := m.ligneChoisie().capture
		if c == nil {
			m.annoncer("Choisis une capture à faire (○) dans la liste")
			return
		}
		g.nom = c.Nom
	} else if c := m.ep.Carnet; len(c) > 0 && c[m.sel].Fichier == "" {
		g.idee = m.sel
	}
	m.guet = g
}

func (m *modele) regarderCapture() tea.Cmd {
	g := m.guet
	if g == nil || g.lit {
		return nil
	}
	g.lit = true
	return func() tea.Msg {
		nom, err := g.regarder()
		return msgCapture{g, nom, err}
	}
}

func (m *modele) lancerMontage(retours string) tea.Cmd {
	e := m.ep
	if len(e.fichiers("prises")) == 0 {
		m.annoncer("✗ Aucune prise dans le dossier prises/ (touche o pour l'ouvrir)")
		return nil
	}
	version := e.Version + 1
	m.commencer(fmt.Sprintf("monte la version %d", version))
	if retours != "" {
		e.Echanges = append(e.Echanges, Replique{DeMoi: true, Texte: retours})
		m.sauver(e)
	}
	reponses := ""
	if e.Attente != nil {
		retours, reponses = "", retours
	}
	copie := *e
	copie.Echanges = append([]Replique{}, e.Echanges...)
	return func() tea.Msg {
		r, err := monter(m.ctx, &copie, version, retours, reponses)
		if !r.nouvelle {
			version = copie.Version
		}
		return msgMontage{e, version, r.texte, r.attente, err}
	}
}

// dire envoie un texte à claude-voix s'il est ouvert ; sinon rien ne se passe.
func (m *modele) dire(e *Episode, texte string) {
	if !m.voix {
		return
	}
	cmd := exec.Command("claude-voix", "envoyer", "--session", "claude-record", "--cwd", e.Dossier)
	cmd.Stdin = strings.NewReader(texte)
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}

func ouvrir(chemin string) {
	cmd := exec.Command("xdg-open", chemin)
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}

// ---- mise à jour -----------------------------------------------------------

func (m *modele) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if cmd, traite := m.majFilm(msg); traite {
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.largeur, m.hauteur = msg.Width, msg.Height
	case tick:
		m.compter()
		return m, tea.Batch(prochainTick(), m.regarderCapture(), m.surveillerEcran())
	case msgIdees:
		m.recevoirIdees(msg)
	case msgResume:
		m.recevoirResume(msg)
	case msgCapture:
		msg.g.lit = false
		if msg.g != m.guet { // annulée pendant la lecture
			if msg.nom != "" {
				_ = os.Remove(filepath.Join(msg.g.ep.Dossier, "images", msg.nom))
			}
			break
		}
		if msg.err != nil {
			m.guet = nil
			m.annoncer("✗ Pas de capture : " + msg.err.Error())
			break
		}
		if msg.nom == "" {
			break
		}
		m.guet = nil
		if e := msg.g.ep; msg.g.idee >= 0 && msg.g.idee < len(e.Carnet) {
			e.Carnet[msg.g.idee].Fichier = msg.nom
			m.sauver(e)
		}
		m.annoncer("✓ Capture images/" + msg.nom)
	case msgVisuels:
		m.recevoirVisuels(msg)
	case msgZoneEcran:
		return m, m.recevoirZone(msg)
	case msgEcranLance, msgEcranFini:
		m.recevoirEcran(msg)
	case msgPublication:
		m.recevoirPublication(msg)
	case msgApercu:
		if msg.err != nil {
			m.annoncer("✗ Aperçu : " + msg.err.Error())
			break
		}
		m.annonce = ""
		ouvrir(msg.video)
	case msgMontage:
		m.occupe = ""
		switch {
		case msg.err != nil:
			m.annoncer("✗ Montage : " + msg.err.Error())
			msg.texte = "Échec : " + msg.err.Error()
		case msg.attente != nil:
			msg.ep.Attente = msg.attente
			m.annoncer("Le réalisateur a des questions avant de monter : r pour répondre")
			m.dire(msg.ep, msg.texte)
		case msg.version == msg.ep.Version:
			msg.ep.Attente = nil
			m.annoncer("Le réalisateur t'a répondu, la vidéo n'a pas changé")
			m.dire(msg.ep, msg.texte)
		default:
			msg.ep.Version, msg.ep.Attente = msg.version, nil
			m.annoncer(fmt.Sprintf("✓ Version %d prête : entrée pour la regarder", msg.version))
			m.dire(msg.ep, msg.texte)
			msg.texte = fmt.Sprintf("Version %d. ", msg.version) + msg.texte
		}
		msg.ep.Bilan = msg.texte
		msg.ep.Echanges = append(msg.ep.Echanges, Replique{Texte: msg.texte})
		m.sauver(msg.ep)
	case msgEdite:
		if msg.err != nil {
			m.annoncer("✗ Éditeur : " + msg.err.Error())
		}
	case tea.MouseMsg:
		return m, m.souris(msg)
	case tea.KeyMsg:
		return m, m.touche(msg)
	default:
		var cmd tea.Cmd
		m.saisie, cmd = m.saisie.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *modele) recevoirIdees(msg msgIdees) {
	m.occupe = ""
	if msg.err != nil { // rien n'est perdu : la position n'avance pas
		m.annoncer("✗ " + msg.err.Error() + " (n pour réessayer)")
		return
	}
	e := msg.ep
	e.Positions[msg.source] = msg.position
	premiere := len(e.Carnet)
	e.Carnet = append(e.Carnet, msg.idees...)
	m.sauver(e)
	if len(msg.idees) == 0 {
		m.annoncer("Rien de notable dans cette session")
		return
	}
	m.annoncer(fmt.Sprintf("✓ %d idée(s) notée(s)", len(msg.idees)))
	if m.ep == e && m.ecran == ecranEpisode && e.Etape == etapeCarnet && !m.enSaisie {
		m.choisir(premiere)
	}
}

func (m *modele) recevoirResume(msg msgResume) {
	m.occupe = ""
	if msg.err != nil {
		m.annoncer("✗ " + msg.err.Error() + " (ctrl+r pour réessayer)")
		return
	}
	e := msg.ep
	e.Discussion = append(e.Discussion, Replique{Texte: msg.r.Reponse})
	m.defile = 0
	if s := strings.TrimSpace(msg.r.Resume); s != "" {
		if e.resume() != msg.resume {
			// Modifié pendant la réflexion : la version de l'utilisateur gagne.
			_ = ecrire(filepath.Join(e.Dossier, "resume-propose.md"), []byte(s+"\n"))
			m.annoncer("Tu as modifié le résumé entre-temps : ma version est dans resume-propose.md")
		} else {
			if msg.resume != "" {
				_ = ecrire(filepath.Join(e.Dossier, "resume-precedent.md"), []byte(msg.resume))
			}
			if err := ecrire(e.cheminResume(), []byte(s+"\n")); err != nil {
				m.annoncer("✗ " + err.Error())
			}
			if len(msg.r.Prises) > 0 {
				e.Prises = msg.r.Prises
			}
			m.annoncer("✓ Résumé mis à jour")
		}
	}
	m.sauver(e)
	m.dire(e, msg.r.Reponse)
}

func (m *modele) allerEtape(n int) tea.Cmd {
	if m.ep == nil || n < 0 || n > etapeFini || n == m.ep.Etape {
		return nil
	}
	if n == etapeFini && m.ep.Version == 0 {
		m.annoncer("✗ Il faut d'abord une version montée")
		return nil
	}
	if m.ep.Etape == etapeCarnet && n == etapeResume {
		if m.occupe != "" {
			m.annoncer("Le réalisateur " + m.occupe + ", encore un instant")
			return nil
		}
		// Sans analyse, il résumerait sans savoir ce qui s'est passé.
		if m.compter(); m.attente > 0 && m.ep.Positions[m.ep.Historique] == 0 {
			m.annoncer("J'analyse d'abord ta session : trie les idées, puis tab pour le résumé")
			return m.analyser()
		}
	}
	m.ep.Etape, m.sel, m.defile, m.defileD = n, 0, 0, 0
	m.fermerSaisie()
	m.sauver(m.ep)
	if n == etapeFini {
		return m.preparerPublication()
	}
	return m.entrer()
}

// entrer prépare l'étape courante : au résumé, le réalisateur parle le premier ;
// à l'étape Validé, il prépare ce qui manque pour publier.
func (m *modele) entrer() tea.Cmd {
	if m.ep.Etape != etapeResume {
		return nil
	}
	cmd := m.ouvrirSaisie("Toi : ")
	if len(m.ep.Discussion) == 0 && m.occupe == "" {
		return tea.Batch(cmd, m.parler())
	}
	return cmd
}

func (m *modele) ouvrirSaisie(invite string) tea.Cmd {
	m.enSaisie = true
	m.saisie.Prompt = invite
	m.saisie.SetValue("")
	return m.saisie.Focus()
}

func (m *modele) fermerSaisie() { m.enSaisie = false; m.saisie.Blur(); m.saisie.SetValue("") }

func (m *modele) accueil() {
	m.ecran, m.ep, m.sel, m.guet = ecranAccueil, nil, 0, nil
	m.fermerSaisie()
	m.episodes = listerEpisodes()
}

func (m *modele) editer(chemin string) tea.Cmd {
	editeur := os.Getenv("EDITOR")
	if editeur == "" {
		editeur = "nano"
	}
	return tea.ExecProcess(exec.Command("sh", "-c", editeur+` "$1"`, "sh", chemin),
		func(err error) tea.Msg { return msgEdite{err} })
}

func (m *modele) taille() int { // nombre de lignes choisissables
	switch {
	case m.ecran == ecranAccueil:
		return len(m.episodes)
	case m.ecran == ecranSessions:
		return len(m.sessions)
	case m.ep.Etape == etapeCarnet:
		return len(m.ep.Carnet)
	case m.ep.Etape == etapeTournage:
		return len(m.ep.lignesTournage())
	case m.ep.Etape == etapeFini:
		return len(lignesFini)
	}
	return 0
}

func (m *modele) choisir(n int) { m.sel = max(min(n, m.taille()-1), 0); m.defileD = 0 }

func (m *modele) touche(msg tea.KeyMsg) tea.Cmd {
	t := msg.String()
	confirme := m.confirme
	m.confirme = ""
	if t == "ctrl+c" {
		return tea.Quit
	}
	if m.film != nil {
		return m.toucheFilm(t)
	}
	if m.ecran == ecranEpisode {
		switch t {
		case "tab":
			return m.allerEtape(m.ep.Etape + 1)
		case "shift+tab":
			return m.allerEtape(m.ep.Etape - 1)
		}
	}
	if m.enSaisie {
		return m.toucheSaisie(msg, t)
	}
	switch t {
	case "up":
		m.choisir(m.sel - 1)
		return nil
	case "down":
		m.choisir(m.sel + 1)
		return nil
	case "pgup":
		m.defileD = max(m.defileD-5, 0)
		return nil
	case "pgdown":
		m.defileD += 5
		return nil
	case "q":
		if (strings.HasPrefix(m.occupe, "monte") || strings.HasPrefix(m.occupe, "prépare")) && confirme != "q" {
			m.confirme = "q"
			m.annoncer("Un travail est en cours et serait perdu : q encore une fois pour quitter")
			return nil
		}
		return tea.Quit
	}
	switch m.ecran {
	case ecranAccueil:
		switch t {
		case "n":
			return m.choisirSession(true)
		case "d":
			m.supprimerEpisode(confirme == "d")
		case "enter":
			if m.sel < len(m.episodes) {
				m.ep, m.ecran, m.sel = m.episodes[m.sel], ecranEpisode, 0
				if err := m.ep.preparer(); err != nil {
					m.annoncer("✗ " + err.Error())
				}
				return m.entrer()
			}
			return m.choisirSession(true)
		}
	case ecranSessions:
		switch t {
		case "esc":
			if m.nouveau {
				m.accueil()
			} else {
				m.ecran, m.sel = ecranEpisode, 0
			}
		case "enter":
			if m.sel >= len(m.sessions) {
				return nil
			}
			s := m.sessions[m.sel]
			if m.nouveau {
				ep, err := creerEpisode(s.Titre, s.Historique)
				if err != nil {
					m.annoncer("✗ " + err.Error())
					return nil
				}
				m.ep = ep
			} else {
				m.ep.Historique = s.Historique
				m.sauver(m.ep)
			}
			m.ecran, m.sel = ecranEpisode, 0
		}
	case ecranEpisode:
		if t == "esc" {
			m.accueil()
			return nil
		}
		return m.toucheEpisode(t, confirme)
	}
	return nil
}

func (m *modele) supprimerEpisode(confirme bool) {
	if m.sel >= len(m.episodes) {
		return
	}
	e := m.episodes[m.sel]
	if m.occupe != "" {
		m.annoncer("Le réalisateur " + m.occupe + " : attends qu'il ait fini pour supprimer")
		return
	}
	if !confirme {
		m.confirme = "d"
		m.annoncer("d encore une fois pour mettre « " + e.Titre + " » à la corbeille, avec ses prises et ses vidéos")
		return
	}
	if err := e.jeter(); err != nil {
		m.annoncer("✗ " + err.Error())
		return
	}
	m.episodes = listerEpisodes()
	m.choisir(m.sel)
	m.annoncer("✓ « " + e.Titre + " » est dans la corbeille")
}

func (m *modele) choisirSession(nouveau bool) tea.Cmd {
	m.sessions, m.nouveau, m.ecran, m.sel = sessionsOuvertes(), nouveau, ecranSessions, 0
	return nil
}

func (m *modele) toucheEpisode(t, confirme string) tea.Cmd {
	e := m.ep
	switch e.Etape {
	case etapeCarnet:
		switch t {
		case "a":
			return m.ouvrirSaisie("Ton idée : ")
		case "c":
			m.guetter()
		case "n":
			return m.analyser()
		case "s":
			if m.attente > 0 && confirme != "s" {
				m.confirme = "s"
				m.annoncer("Session pas encore analysée : n pour l'analyser, s encore une fois pour en changer")
				return nil
			}
			return m.choisirSession(false)
		case "d":
			if len(e.Carnet) == 0 {
				return nil
			}
			if confirme != "d" {
				m.confirme = "d"
				m.annoncer("d encore une fois pour supprimer « " + e.Carnet[m.sel].Titre + " »")
				return nil
			}
			e.Carnet = append(e.Carnet[:m.sel:m.sel], e.Carnet[m.sel+1:]...)
			if m.guet != nil {
				m.guet.idee = -1 // les index ont bougé
			}
			m.choisir(m.sel)
			m.annonce = ""
			m.sauver(e)
		}
	case etapeTournage:
		switch t {
		case "f":
			return m.filmer()
		case "enter":
			return m.revoir()
		case "c":
			m.guetter()
		case "s":
			return m.basculerEcran()
		case "v":
			return m.lancerVisuels("")
		case "r":
			if m.occupe != "" {
				m.annoncer("Le réalisateur " + m.occupe + ", encore un instant")
				return nil
			}
			if f := m.ligneChoisie().image; f != "" {
				return m.ouvrirSaisie("À changer dans " + f + ", ou visuel à créer : ")
			}
			return m.ouvrirSaisie("Visuel à créer : ")
		case "o":
			ouvrir(filepath.Join(e.Dossier, map[bool]string{true: "prises", false: "images"}[m.ligneChoisie().prise != nil || m.ligneChoisie().ecran != ""]))
		case "e":
			return m.editer(e.cheminResume())
		}
	case etapeFini:
		return m.toucheFini(t)
	case etapeMontage:
		switch t {
		case "o":
			if _, err := os.Stat(e.cheminChoix()); err == nil && e.Attente != nil {
				ouvrir(e.cheminChoix())
				return nil
			}
			ouvrir(filepath.Join(e.Dossier, map[bool]string{true: "prises", false: "montage"}[e.Version == 0]))
		case "i":
			ouvrir(filepath.Join(e.Dossier, "images"))
		case "enter":
			if e.Version > 0 {
				ouvrir(e.video())
			}
		case "m", "r":
			if m.occupe != "" {
				m.annoncer("Le réalisateur travaille déjà")
				return nil
			}
			if e.Attente != nil {
				if t == "m" {
					return m.lancerMontage("Décide toi-même.")
				}
				return m.ouvrirSaisie("Tes réponses : ")
			}
			if e.Version == 0 {
				return m.lancerMontage("")
			}
			return m.ouvrirSaisie("Tes retours : ")
		case "v":
			return m.allerEtape(etapeFini)
		}
	}
	return nil
}

func (m *modele) toucheSaisie(msg tea.KeyMsg, t string) tea.Cmd {
	e := m.ep
	auResume := e.Etape == etapeResume
	switch t {
	case "esc":
		if auResume {
			m.accueil()
		} else {
			m.fermerSaisie()
		}
		return nil
	case "pgup":
		m.defile += 5
		return nil
	case "pgdown":
		m.defile = max(m.defile-5, 0)
		return nil
	case "up", "down":
		m.defileD = max(m.defileD+map[string]int{"up": -2, "down": 2}[t], 0)
		return nil
	case "ctrl+e":
		if auResume {
			return m.editer(e.cheminResume())
		}
	case "ctrl+v":
		if auResume {
			m.voix = !m.voix
			return nil
		}
	case "ctrl+r":
		if auResume && m.occupe == "" && (len(e.Discussion) == 0 || e.Discussion[len(e.Discussion)-1].DeMoi) {
			return m.parler()
		}
		return nil
	case "enter":
		texte := strings.TrimSpace(m.saisie.Value())
		if texte == "" {
			return nil
		}
		if m.occupe != "" && e.Etape != etapeCarnet {
			m.annoncer("Le réalisateur " + m.occupe + ", encore un instant")
			return nil // le texte reste dans la saisie
		}
		switch e.Etape {
		case etapeCarnet:
			e.Carnet = append(e.Carnet, Idee{Heure: time.Now().Format("15:04"), Titre: tronquer(texte, 40), Quoi: texte, DeMoi: true})
			m.fermerSaisie()
			m.sel = len(e.Carnet) - 1
			m.sauver(e)
		case etapeResume:
			e.Discussion = append(e.Discussion, Replique{DeMoi: true, Texte: texte})
			m.saisie.SetValue("")
			m.defile = 0
			m.sauver(e)
			return m.parler()
		case etapeTournage:
			m.fermerSaisie()
			return m.lancerVisuels(texte)
		case etapeMontage:
			m.fermerSaisie()
			return m.lancerMontage(texte)
		case etapeFini:
			m.fermerSaisie()
			return m.publier(texte, m.sel)
		}
		return nil
	}
	var cmd tea.Cmd
	m.saisie, cmd = m.saisie.Update(msg)
	return cmd
}

// ---- affichage -------------------------------------------------------------

var (
	rose, vert, gris = lipgloss.Color("212"), lipgloss.Color("42"), lipgloss.Color("240")

	styleTitre    = lipgloss.NewStyle().Bold(true).Foreground(rose)
	styleDiscret  = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	styleNom      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	styleOK       = lipgloss.NewStyle().Bold(true).Foreground(vert)
	styleAttente  = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	styleErreur   = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	styleBouton   = lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Background(lipgloss.Color("237")).Padding(0, 1)
	stylePrincip  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(rose).Padding(0, 1)
	styleOnglet   = lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Padding(0, 1)
	styleOngletOn = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(rose).Padding(0, 1)
	styleCadre    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(gris).Padding(0, 1)
)

type bouton struct {
	nom, touche string
	principal   bool // l'action principale de l'écran
}

func (m *modele) boutons() []bouton {
	switch m.ecran {
	case ecranAccueil:
		return []bouton{{"Nouvel épisode", "n", true}, {"Ouvrir", "enter", false}, {"Supprimer", "d", false}, {"Quitter", "q", false}}
	case ecranSessions:
		return []bouton{{"Suivre", "enter", true}, {"Retour", "esc", false}}
	}
	if m.film != nil {
		return m.boutonsFilm()
	}
	if m.enSaisie && m.ep.Etape != etapeResume {
		return []bouton{{"Valider", "enter", true}, {"Annuler", "esc", false}}
	}
	switch m.ep.Etape {
	case etapeCarnet:
		capture := "Capture"
		if m.guet != nil {
			capture = "Annuler la capture"
		}
		// L'action principale : analyser tant qu'il reste des réponses à lire.
		return []bouton{{"Analyser la session", "n", m.attente > 0}, {"Faire le résumé", "tab", m.attente == 0},
			{"Ajouter une idée", "a", false}, {capture, "c", false}, {"Supprimer", "d", false}, {"Session", "s", false}, {"Accueil", "esc", false}}
	case etapeResume:
		voix := "Voix : oui"
		if !m.voix {
			voix = "Voix : non"
		}
		return []bouton{{"Envoyer", "enter", true}, {"Modifier le résumé", "ctrl+e", false}, {voix, "ctrl+v", false},
			{"Tournage", "tab", false}, {"Accueil", "esc", false}}
	case etapeTournage:
		// L'action principale dépend de la ligne choisie.
		var l []bouton
		switch x := m.ligneChoisie(); {
		case m.ecranFilme != nil:
			return []bouton{{"Arrêter l'enregistrement", "s", true}, {"Accueil", "esc", false}}
		case m.guet != nil:
			l = []bouton{{"Annuler la capture", "c", true}}
		case x.capture != nil:
			l = []bouton{{"Capturer", "c", true}}
		case x.image != "" || x.ecran != "":
			l = []bouton{{"Regarder", "enter", true}}
		default:
			l = []bouton{{"Filmer", "f", true}, {"Revoir", "enter", false}}
		}
		return append(l, bouton{"Filmer l'écran", "s", false}, bouton{"Créer les visuels", "v", false}, bouton{"Demander un visuel", "r", false}, bouton{"Montage", "tab", false},
			bouton{"Ouvrir le dossier", "o", false}, bouton{"Modifier le résumé", "e", false}, bouton{"Accueil", "esc", false})
	case etapeMontage:
		if m.ep.Attente != nil {
			return []bouton{{"Répondre", "r", true}, {"Décide pour moi", "m", false}, {"Voir les choix", "o", false},
				{"Ajouter des images", "i", false}, {"Accueil", "esc", false}}
		}
		if m.ep.Version == 0 {
			return []bouton{{"Monter", "m", true}, {"Ouvrir les prises", "o", false}, {"Accueil", "esc", false}}
		}
		return []bouton{{"Regarder", "enter", true}, {"Donner mes retours", "r", false}, {"Valider", "v", false}, {"Accueil", "esc", false}}
	}
	return m.boutonsFini()
}

func (b bouton) rendre() string {
	if b.touche == "" {
		return styleBouton.Render(b.nom)
	}
	s := styleBouton
	if b.principal {
		s = stylePrincip
	}
	return s.Render(b.nom + " [" + map[string]string{"enter": "entrée", "esc": "échap"}[b.touche] + map[bool]string{true: "", false: b.touche}[b.touche == "enter" || b.touche == "esc"] + "]")
}

// rangees répartit les boutons sur autant de lignes que nécessaire.
func (m *modele) rangees() [][]bouton {
	var res [][]bouton
	x := 0
	for _, b := range m.boutons() {
		l := lipgloss.Width(b.rendre()) + 1
		if len(res) == 0 || x+l > m.largeur {
			res, x = append(res, nil), 0
		}
		res[len(res)-1] = append(res[len(res)-1], b)
		x += l
	}
	return res
}

const hautCorps = 4 // titre, onglets, annonce, ligne vide

func (m *modele) hauteurCorps() int {
	h := m.hauteur - hautCorps - len(m.rangees()) - 1
	if m.enSaisie {
		h--
	}
	return max(h, 5)
}

func (m *modele) largeurGauche() int { return m.largeur * 2 / 5 }

func (m *modele) souris(msg tea.MouseMsg) tea.Cmd {
	if msg.Action != tea.MouseActionPress {
		return nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp, tea.MouseButtonWheelDown:
		pas := 2
		if msg.Button == tea.MouseButtonWheelUp {
			pas = -2
		}
		if m.ecran == ecranEpisode && m.ep.Etape == etapeResume && msg.X < m.largeur/2 {
			m.defile = max(m.defile-pas, 0)
		} else if m.film == nil && m.taille() > 0 && (m.ecran != ecranEpisode || msg.X < m.largeurGauche()) {
			m.choisir(m.sel + pas/2)
		} else {
			m.defileD = max(m.defileD+pas, 0)
		}
		return nil
	case tea.MouseButtonLeft:
	default:
		return nil
	}
	if msg.Y == 1 && m.ecran == ecranEpisode && m.film == nil {
		x := 0
		for i := range nomsEtapes {
			x += lipgloss.Width(m.onglet(i)) + 1
			if msg.X < x {
				return m.allerEtape(i)
			}
		}
		return nil
	}
	rangees := m.rangees()
	if y := msg.Y - (m.hauteur - len(rangees)); y >= 0 && y < len(rangees) {
		x := 0
		for _, b := range rangees[y] {
			x += lipgloss.Width(b.rendre()) + 1
			if msg.X < x {
				return m.touche(versTouche(b.touche))
			}
		}
		return nil
	}
	// Liste de gauche : un cadre, puis une ligne par élément.
	y := msg.Y - hautCorps - 1
	if m.film == nil && y >= 0 && y < m.hauteurListe()-2 && m.taille() > 0 && (m.ecran != ecranEpisode || msg.X < m.largeurGauche()) {
		if i := y + m.premier(); i < m.taille() {
			if i == m.sel && m.ecran != ecranEpisode {
				return m.touche(versTouche("enter"))
			}
			m.choisir(i)
		}
	}
	return nil
}

func versTouche(t string) tea.KeyMsg {
	switch t {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "ctrl+e":
		return tea.KeyMsg{Type: tea.KeyCtrlE}
	case "ctrl+v":
		return tea.KeyMsg{Type: tea.KeyCtrlV}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(t)}
}

// premier : premier élément visible de la liste, pour garder la sélection à l'écran.
func (m *modele) premier() int { return max(m.sel-(m.hauteurListe()-2)+1, 0) }

func (m *modele) hauteurListe() int {
	h := m.hauteurCorps()
	if m.ecran == ecranEpisode && m.ep.Etape == etapeTournage {
		return min(max(m.taille(), 1)+2, h/2)
	}
	return h
}

func (m *modele) onglet(i int) string {
	nom := fmt.Sprintf("%d %s", i+1, nomsEtapes[i])
	switch {
	case i == m.ep.Etape:
		return styleOngletOn.Render(nom)
	case i < m.ep.Etape:
		return styleOnglet.Foreground(vert).Render("✓" + nom[1:])
	}
	return styleOnglet.Render(nom)
}

// cadre affiche des lignes dans une boîte de taille fixe, à partir de la ligne debut.
func cadre(texte string, largeur, hauteur, debut int, bas bool) string {
	in := max(largeur-4, 10)
	lignes := strings.Split(lipgloss.NewStyle().Width(in).Render(texte), "\n")
	h := max(hauteur-2, 1)
	reste := max(len(lignes)-h, 0)
	if bas { // debut compte alors à partir de la fin
		debut = reste - min(debut, reste)
	}
	debut = min(debut, reste)
	lignes = lignes[debut:min(debut+h, len(lignes))]
	return styleCadre.Width(largeur - 2).Height(h).Render(strings.Join(lignes, "\n"))
}

func (m *modele) liste(lignes []string, largeur int) string {
	return m.listeHaute(lignes, largeur, m.hauteurListe())
}

func (m *modele) listeHaute(lignes []string, largeur, h int) string {
	var vues []string
	for i := m.premier(); i < len(lignes) && len(vues) < h-2; i++ {
		l := runewidth.Truncate(lignes[i], largeur-6, "…")
		if i == m.sel {
			l = styleTitre.Render("▸ " + l)
		} else {
			l = "  " + l
		}
		vues = append(vues, l)
	}
	return cadre(strings.Join(vues, "\n"), largeur, h, 0, false)
}

func (m *modele) View() string {
	titre := styleTitre.Render("🎬 claude-record")
	onglets := ""
	if m.ecran == ecranEpisode {
		titre += "  " + styleNom.Render(runewidth.Truncate(m.ep.Titre, max(m.largeur-60, 10), "…")) + "  " + m.etat()
		for i := range nomsEtapes {
			onglets += m.onglet(i) + " "
		}
	}
	annonce := ""
	if time.Now().Before(m.annonceJusqua) {
		s := styleOK
		if strings.HasPrefix(m.annonce, "✗") {
			s = styleErreur
		}
		annonce = s.Render(runewidth.Truncate(strings.ReplaceAll(m.annonce, "\n", " "), m.largeur-1, "…"))
	}
	var pied []string
	if m.enSaisie {
		m.saisie.Width = max(m.largeur-runewidth.StringWidth(m.saisie.Prompt)-2, 10)
		pied = append(pied, m.saisie.View())
	}
	for _, r := range m.rangees() {
		var l []string
		for _, b := range r {
			l = append(l, b.rendre())
		}
		pied = append(pied, strings.Join(l, " "))
	}
	corps := lipgloss.NewStyle().Height(m.hauteurCorps()).MaxHeight(m.hauteurCorps()).Render(m.corps())
	return strings.Join([]string{titre, onglets, annonce, "", corps, "", strings.Join(pied, "\n")}, "\n")
}

func (m *modele) etat() string {
	switch {
	case m.ecranFilme != nil:
		return styleErreur.Render("● écran enregistré " + minutes(time.Since(m.ecranFilme.depuis)))
	case m.occupe != "":
		quoi, _ := avancement.Load().(string)
		if quoi == "" || !strings.HasPrefix(m.occupe, "monte") {
			quoi = m.occupe
		}
		return styleAttente.Render(fmt.Sprintf("● le réalisateur %s… %s", quoi, minutes(time.Since(m.depuis))))
	case m.guet != nil:
		return styleAttente.Render("◉ fais ta capture d'écran, je la récupère")
	case m.ep.Etape != etapeCarnet:
		return ""
	case m.ep.Historique == "":
		return styleDiscret.Render("aucune session suivie")
	case m.attente == 0:
		return styleDiscret.Render("rien de nouveau à analyser")
	}
	return styleOK.Render(fmt.Sprintf("● %d réponse(s) à analyser", m.attente))
}

func (m *modele) corps() string {
	l, h := m.largeur, m.hauteurCorps()
	var lignes []string
	switch m.ecran {
	case ecranAccueil:
		if len(m.episodes) == 0 {
			return cadre("Aucun épisode pour l'instant.\n\nOuvre ta session Claude Code, puis crée un épisode : travaille. À la fin, le réalisateur analysera la session et remplira son carnet.", l, h, 0, false)
		}
		for _, e := range m.episodes {
			lignes = append(lignes, fmt.Sprintf("%-10s %s", nomsEtapes[e.Etape], e.Titre))
		}
		return m.liste(lignes, l)
	case ecranSessions:
		if len(m.sessions) == 0 {
			return cadre("Aucune session Claude Code ouverte avec un échange. Lance-la dans un autre terminal, puis reviens.", l, h, 0, false)
		}
		for _, s := range m.sessions {
			lignes = append(lignes, s.Titre+"   "+strings.Replace(s.Cwd, maison(), "~", 1))
		}
		return m.liste(lignes, l)
	}
	e := m.ep
	g := m.largeurGauche()
	if m.film != nil {
		return m.corpsFilm(l, h)
	}
	switch e.Etape {
	case etapeCarnet:
		if len(e.Carnet) == 0 {
			return cadre("Le carnet est vide.\n\nTravaille normalement, je ne consomme rien pendant ce temps. Appuie sur c puis fais ta capture d'écran habituelle : je la range ici. Appuie sur a pour noter une idée.\n\nQuand tu as fini, appuie sur n : je lis toute la session d'un coup et je note ce qui pourrait nourrir la vidéo.", l, h, 0, false)
		}
		for _, i := range e.Carnet {
			marque := " "
			if i.Fichier != "" {
				marque = "▣"
			} else if i.DeMoi {
				marque = "✎"
			}
			lignes = append(lignes, i.Heure+" "+marque+" "+i.Titre)
		}
		return lipgloss.JoinHorizontal(lipgloss.Top, m.liste(lignes, g), cadre(detail(e.Carnet[m.sel]), l-g, h, m.defileD, false))
	case etapeResume:
		var b strings.Builder
		for _, r := range e.Discussion {
			if r.DeMoi {
				b.WriteString(styleNom.Render("Toi") + "\n" + r.Texte + "\n\n")
			} else {
				b.WriteString(styleTitre.Render("Réalisateur") + "\n" + r.Texte + "\n\n")
			}
		}
		resume := e.resume()
		if resume == "" {
			resume = styleDiscret.Render("Le résumé de ta session apparaîtra ici. Tu raconteras le reste avec tes mots.")
		}
		return lipgloss.JoinHorizontal(lipgloss.Top, cadre(strings.TrimSpace(b.String()), l/2, h, m.defile, true), cadre(resume, l-l/2, h, m.defileD, false))
	case etapeTournage:
		return m.corpsTournage(l, h)
	case etapeMontage:
		t := styleNom.Render("Pas encore de version montée") + "\n\nJe regarde tes images et tes prises, je te pose mes questions s'il le faut, puis je monte. Je regarde ensuite le résultat et je le corrige avant de te le montrer. Je prends mon temps : tu peux faire autre chose."
		if e.Version > 0 {
			t = styleNom.Render(fmt.Sprintf("Version %d", e.Version)) + styleDiscret.Render("  regarde-la, puis donne tes retours ou valide")
		}
		echanges := e.Echanges
		if len(echanges) == 0 && e.Bilan != "" { // épisode d'avant l'historique
			echanges = []Replique{{Texte: e.Bilan}}
		}
		for i := len(echanges) - 1; i >= 0; i-- { // le plus récent en haut
			qui := styleTitre.Render("Réalisateur")
			if echanges[i].DeMoi {
				qui = styleNom.Render("Toi")
			}
			t += "\n\n" + qui + "\n" + echanges[i].Texte
		}
		return cadre(t, l, h, m.defileD, false)
	}
	return m.corpsFini(l, h)
}

func detail(i Idee) string {
	t := styleNom.Render(i.Titre) + "\n\n" + i.Quoi
	for _, l := range [][2]string{{"Pourquoi ça peut plaire", i.Pourquoi}, {"Je te demanderai", i.Question}, {"À l'écran", i.Image}, {"Capture", i.Fichier}} {
		if l[1] != "" {
			t += "\n\n" + styleDiscret.Render(l[0]) + "\n" + l[1]
		}
	}
	return t
}

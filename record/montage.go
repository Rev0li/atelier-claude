package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Le montage : Claude choisit des phrases et des images (le découpage), ce
// fichier coupe, sous-titre et assemble. Claude ne touche jamais à ffmpeg.

type Plan struct {
	Prise     string  `json:"prise"`
	Phrases   []int   `json:"phrases"`
	DebutA    string  `json:"debut_a"`   // premiers mots gardés de la première phrase
	FinApres  string  `json:"fin_apres"` // derniers mots gardés de la dernière phrase
	Vitesse   float64 `json:"vitesse"`
	Image     string  `json:"image"`
	Zone      []int   `json:"zone,omitempty"`     // partie montrée : x, y, largeur, hauteur
	ZoneFin   []int   `json:"zone_fin,omitempty"` // où le mouvement finit
	Depart    float64 `json:"depart,omitempty"`   // seconde où commence une vidéo montrée
	Titre     string  `json:"titre"`
	SousTitre string  `json:"sous_titre"`
}

type Correction struct {
	Lu    string `json:"lu"`
	Juste string `json:"juste"`
}

type Decoupage struct {
	Reponse     string       `json:"reponse"`
	Questions   []Question   `json:"questions,omitempty"`
	Plans       []Plan       `json:"plans"`
	Corrections []Correction `json:"corrections"`

	Illustrations []Illustration `json:"illustrations"`

	Musique   Musique    `json:"musique"`
	Bruitages []Bruitage `json:"bruitages"`
	Lecons    []string   `json:"lecons,omitempty"` // ce qu'il faut retenir pour les épisodes suivants
}

const tacheMontage = `ÉTAPE MONTAGE. Il te délègue entièrement le montage : il ne veut plus en faire. Tu es monteur et réalisateur, et tu réponds du résultat. Prends le temps de réfléchir ; la qualité passe avant la vitesse. Un programme coupe, zoome, sous-titre et assemble selon ton découpage.

TA MÉTHODE
1. Regarde. Ouvre avec Read les vues de toutes les images et prises qui pourraient servir. Ne juge jamais une image sur son nom. Les vues des images portent une grille graduée en pixels de l'original.
2. Réfléchis. Quelle est l'idée de la vidéo en une phrase ? Pour chaque phrase dite, que doit voir le spectateur pour comprendre, et où exactement dans l'image ? Qu'est-ce qui accroche au début, qu'est-ce qui lasse ?
3. Questionne-le si un vrai choix lui revient (voir questions). Sinon décide.
4. Découpe. Puis relis ton découpage phrase par phrase contre les images avant de répondre.
5. On te montrera ensuite la vidéo montée en planches : tu la critiqueras sans indulgence et la corrigeras.

LE BUT : une vidéo verticale de 35 à 60 secondes, sur UN seul sujet, qu'on comprend sans rien connaître et qu'on regarde jusqu'au bout, sur un téléphone.
- Commence par la phrase la plus forte. Coupe sans regret : essais ratés, répétitions (garde le meilleur essai, souvent le dernier), digressions, détails techniques.
- Les phrases mises bout à bout forment un récit fluide et des phrases complètes. Tu peux changer l'ordre ou prendre une phrase dans une autre prise.
- Le résumé dit le sujet. Il raconte librement, sans script : il cherche ses mots, se répète, change d'ordre. À toi de garder le meilleur ; ce qu'il a vraiment dit l'emporte sur le résumé.
- L'image prouve ce qui est dit, au moment où c'est dit. Une image sans rapport est pire que son visage. « Voici le résultat » montre le résultat, pas l'ancien état.
- Une remarque qu'il fait sur un plan vaut pour tous les plans semblables. Relis tous vos échanges : ne refais jamais ce qu'il a déjà reproché.

questions : 4 au plus, une seule fois, avant le premier montage ou après ses retours. Il aime être consulté sur les choix qui se voient, pas sur le reste. Demande quand la réponse change vraiment la vidéo et que tu ne peux pas la déduire : ses images contredisent ce qu'il dit ou ne le montrent pas (ne contourne jamais ce cas en silence), deux captures qui se valent pour un moment clé, une animation sur mesure ou une vraie vidéo de son écran qu'il tournerait, une image qui manque, un angle. Chaque question tient en une phrase simple, avec 2 à 4 options concrètes, ta préférée en premier avec « (mon choix) ». image d'une option : son chemin exact s'il y en a une, sinon vide. Quand une courte vidéo ou une capture de lui serait nettement meilleure, demande-la, en disant quoi filmer. Pas de question technique, rien que tu saches décider seul. Si tu poses des questions, rends plans vide. Sinon, liste vide.

plans : dans l'ordre de la vidéo.
- prise : nom exact du fichier. phrases : numéros de cette prise, dans l'ordre voulu.
- debut_a : vide, sauf si la première phrase du plan commence mal : recopie alors les 2 ou 3 premiers mots à garder, ce qui précède est coupé.
- fin_apres : vide, sauf si la dernière phrase du plan finit mal (hésitation, mot en suspens) : recopie alors les 2 ou 3 derniers mots à garder, la suite est coupée. Préfère cela à jeter une phrase utile au récit.
- Un bout isolé d'un ou deux mots, très court, est souvent une hésitation que la transcription a mal rendue : le mot est redit au début de la phrase suivante, même si le texte ne le montre pas. S'il te signale une hésitation, retire ce bout.
- vitesse : 1 d'habitude ; de 1.03 à 1.15 pour donner du rythme à un passage lent, sans que cela s'entende. Garde 1 pour l'aveu et la phrase forte.
- image : vide pour montrer la prise elle-même. Sinon le chemin exact d'une image, d'une vidéo ou d'une prise sans parole, montrée pendant qu'on entend la voix. Les images en .html sont tes animations, souvent préparées avec lui au tournage. Change d'image ou de zone toutes les 2 à 5 secondes.
- zone : la partie de l'image à montrer, [x, y, largeur, hauteur] en pixels de l'original, lue sur la grille. Elle remplit une fenêtre de 1000x1080 au-dessus des sous-titres, et s'élargit si ses proportions diffèrent. OBLIGATOIRE en pratique pour une capture d'écran : entière, elle est illisible sur un téléphone. Vise la carte, la ligne ou le bouton dont il parle ; un texte à lire veut une zone de 500 à 1100 pixels de large pour une capture de 2160. Évite les parties floutées ou masquées. Pour une vidéo, la zone est fixe. Liste vide : image entière, ou pour une animation.
- zone_fin : où le mouvement arrive, mêmes règles. Sert à descendre dans une longue page ou à se rapprocher d'un détail. Liste vide : presque fixe. Un mouvement doit rester lent assez pour qu'on lise.
- depart : pour une vidéo montrée, la seconde où elle commence. Sinon 0.
- Une voix off filmée (nom avec « voix », fichier vidéo) permet des plans de coupe sur lui : reviens à son visage (image vide) une à trois fois au milieu de la voix off, entre deux images, dans un plan à part d'une phrase courte de 1 à 3 secondes. Les réactions (« bof », « pas fan ») et les phrases qui tranchent s'y prêtent le mieux : garde-les. Jamais juste avant ou après un autre plan de visage, ouverture et fin comprises. Termine sur son visage si la fin est filmée. Une prise de son seul (.wav) sans image donne de grands mots sur fond sombre : 4 secondes de suite au plus.
- Un enregistrement d'écran (prise « ecran-… ») montre son PC : une démonstration, ou Claude qui lui répond à voix haute (claude-voix). S'il a des phrases, fais-en des plans avec image vide : on voit l'écran en direct et on entend sa voix, dans la même synchronisation. Mets zone pour cadrer sur la partie utile (zone_fin vide). C'est une preuve forte et un bon contraste avec sa voix : garde des extraits courts, et ne fais jamais passer cette voix pour la sienne. Sans phrase, il sert d'image « prises/… » sous sa voix, avec depart et zone.
- titre : 2 à 5 mots affichés en haut pendant le plan, rarement ; sinon vide.
- sous_titre : vide, car les sous-titres viennent de la voix. Seulement pour une phrase en anglais : sa traduction française.
illustrations : les animations que tu fais dessiner, ou redessiner. nom : court, en minuscules avec des tirets ; reprends le nom existant pour la modifier. description : ce qu'on voit et ce qui bouge, en 2 à 6 phrases précises, avec les zones en pixels des captures à intégrer, et ce qu'on doit comprendre. Utilise-la ensuite comme image « images/nom.html », dans un seul plan ou des plans qui se suivent. Pour montrer simplement une partie d'une capture, la zone suffit : réserve l'animation à ce qu'elle seule explique (avant et après, transformation, idée abstraite). 4 au plus par version. Liste vide si rien n'est à dessiner.
La miniature et la description se préparent à l'étape Validé, pas ici. S'il en demande une, dis-le-lui, et rends plans vide s'il ne demande rien d'autre.
corrections : mots mal transcrits à corriger dans les sous-titres (lu : tel qu'écrit, juste : la bonne graphie).
Le son est nettoyé, égalisé et remis à niveau par le programme. S'il entend encore du bruit, dis-le simplement, sans lui demander de le traiter.
musique : un fond sous sa voix, pris dans la bibliothèque (SONS DISPONIBLES). nom : vide pour aucune musique. Le programme la baisse sous la voix ; volume : 0 d'habitude, en dB de -12 à 6 s'il la trouve trop forte ou trop faible. jusqua : le numéro du plan (à partir de 1) où elle s'arrête, souvent la phrase de fin, pour la laisser seule ; 0 pour aller jusqu'au bout.
bruitages : de petits sons qui soulignent un geste à l'écran ; ils allègent le ton. son : nom exact d'un bruitage. plan : numéro du plan, à partir de 1. mot : un mot de ce plan, tel qu'écrit, où le son tombe ; vide pour le début du plan. decalage : secondes ajoutées, de -1 à 3, pour tomber sur un instant d'animation (un clic, une case cochée). Peu et justes : un son pour un mouvement qu'on voit, jamais sur chaque coupe.
Tant que vos échanges et ses goûts appris ne disent rien du son, demande-lui une fois son goût (musique ou non, quel style, bruitages ou non) dans tes questions.
lecons : ce qui vaudra aussi pour ses prochains épisodes, appris de ses réponses et de ses retours : un goût, un refus, une habitude (« musique posée plutôt que joyeuse », « garder les clins d'œil de fin »). Une phrase courte chacune, ni détail propre à cet épisode ni ce qui est déjà dans ses goûts appris. Souvent vide.
reponse : 70 mots au plus, texte simple, car c'est lu à voix haute. Avec des questions : une phrase qui dit ton idée pour la vidéo. Sinon : ce que raconte cette version, ce que tu as changé, et ce qui reste imparfait. Applique tous ses retours ; signale seulement ce qui est impossible (phrase qu'il n'a pas dite, son absent de la bibliothèque) avec quoi faire à la place.`

const schemaMontage = `{"type":"object","additionalProperties":false,"required":["reponse","questions","plans","corrections","illustrations","musique","bruitages","lecons"],"properties":{"reponse":{"type":"string"},"questions":{"type":"array","maxItems":4,"items":{"type":"object","additionalProperties":false,"required":["question","options"],"properties":{"question":{"type":"string"},"options":{"type":"array","maxItems":4,"items":{"type":"object","additionalProperties":false,"required":["texte","image"],"properties":{"texte":{"type":"string"},"image":{"type":"string"}}}}}}},"plans":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["prise","phrases","debut_a","fin_apres","vitesse","image","zone","zone_fin","depart","titre","sous_titre"],"properties":{"prise":{"type":"string"},"phrases":{"type":"array","items":{"type":"integer"}},"debut_a":{"type":"string"},"fin_apres":{"type":"string"},"vitesse":{"type":"number"},"image":{"type":"string"},"zone":{"type":"array","maxItems":4,"items":{"type":"integer"}},"zone_fin":{"type":"array","maxItems":4,"items":{"type":"integer"}},"depart":{"type":"number"},"titre":{"type":"string"},"sous_titre":{"type":"string"}}}},"corrections":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["lu","juste"],"properties":{"lu":{"type":"string"},"juste":{"type":"string"}}}},"illustrations":{"type":"array","maxItems":4,"items":{"type":"object","additionalProperties":false,"required":["nom","description"],"properties":{"nom":{"type":"string"},"description":{"type":"string"}}}},"musique":{"type":"object","additionalProperties":false,"required":["nom","volume","jusqua"],"properties":{"nom":{"type":"string"},"volume":{"type":"number"},"jusqua":{"type":"integer"}}},"bruitages":{"type":"array","maxItems":30,"items":{"type":"object","additionalProperties":false,"required":["son","plan","mot","decalage"],"properties":{"son":{"type":"string"},"plan":{"type":"integer"},"mot":{"type":"string"},"decalage":{"type":"number"}}}},"lecons":{"type":"array","maxItems":5,"items":{"type":"string"}}}}`

const demandeRelecture = `VOICI TA VERSION MONTÉE. Ouvre chaque planche avec Read et critique-la comme un spectateur exigeant, puis comme lui, ses retours en tête.
Pour chaque plan : l'image montre-t-elle ce qui est dit à cet instant ? Est-elle assez grande et bien cadrée pour être lue sur un téléphone ? Une étiquette, un cadre ou un texte est-il faux, coupé, flouté ou caché ? Le même plan traîne-t-il ? Chacune de ses remarques est-elle vraiment traitée, partout ?
S'il reste un défaut réel, rends le découpage complet corrigé ; illustrations : seulement celles à redessiner, avec ce qui n'allait pas. Les sons ne s'entendent pas sur les planches : vérifie seulement que chaque bruitage tombe sur un geste visible. Si tout est bon, rends plans vide. Plus de questions à ce stade. reponse : le compte rendu final pour lui.

`

const relecturesMax = 2

// avancement dit où en est un montage, qui peut durer.
var avancement atomic.Value

func avancer(quoi string) { avancement.Store(quoi) }

type resultatMontage struct {
	texte    string
	nouvelle bool     // une nouvelle vidéo existe
	attente  *Attente // il faut d'abord ses réponses
}

// monter réfléchit, pose ses questions s'il en a, puis monte, se relit et se
// corrige. Toute la version se fait dans une seule conversation avec Claude.
// reponses : ses réponses aux questions de e.Attente, vide sinon.
func monter(ctx context.Context, e *Episode, version int, retours, reponses string) (r resultatMontage, err error) {
	ctx, fin := context.WithTimeout(ctx, 2*time.Hour)
	defer fin()
	avancer("écoute tes prises")
	voix, err := transcrire(ctx, e)
	if err != nil {
		return r, err
	}
	avancer("prépare les images à regarder")
	images := vues(ctx, e)
	conversation := moyens{regarder: true, effort: "high", session: nouvelleSession()}
	demande := demandeMontage(e, voix, images, retours)
	var d Decoupage
	parler := func(message string) error {
		d = Decoupage{}
		err := demanderAvec(ctx, e.Dossier, tacheMontage, message, schemaMontage, conversation, &d)
		conversation.reprise = true
		return err
	}
	avancer("regarde les images et réfléchit")
	if e.Attente != nil {
		suite := "\n\nSES RÉPONSES À TES QUESTIONS :\n" + reponses + "\n\nPlus de questions : décide et rends le découpage."
		retours = e.Attente.Retours
		conversation.session, conversation.reprise = e.Attente.Session, true
		err = parler("IMAGES DISPONIBLES MAINTENANT (il a pu en ajouter) :\n" + images + suite)
		if err != nil && ctx.Err() == nil { // conversation perdue : on repart de l'historique écrit
			conversation.session, conversation.reprise = nouvelleSession(), false
			err = parler(demandeMontage(e, voix, images, retours) + suite)
		}
	} else {
		err = parler(demande)
	}
	if err != nil {
		return r, err
	}
	if len(d.Questions) > 0 && e.Attente == nil {
		dessinerChoix(ctx, e, d.Questions)
		return resultatMontage{texte: d.Reponse + texteQuestions(d.Questions), attente: &Attente{conversation.session, retours}}, nil
	}
	for essai := 0; ; essai++ {
		if len(d.Plans) == 0 && retours != "" {
			return resultatMontage{texte: d.Reponse}, nil
		}
		err := verifier(e, voix, d)
		if err == nil {
			break
		}
		if essai == 2 {
			return r, fmt.Errorf("découpage impossible : %w", err)
		}
		if err := parler("TON DÉCOUPAGE EST REFUSÉ : " + err.Error() + "\nRends-le complet et corrigé, sans question."); err != nil {
			return r, err
		}
	}
	lecons := d.Lecons
	duree, err := realiser(ctx, e, voix, d, version)
	if err != nil {
		return r, err
	}
	bonne, reponse := d, d.Reponse
	for n := 1; n <= relecturesMax; n++ {
		avancer(fmt.Sprintf("regarde sa vidéo et la critique (relecture %d)", n))
		planches, err := relire(ctx, e, voix, bonne, version)
		if err != nil || ctx.Err() != nil {
			break // la version montée reste bonne à montrer
		}
		rappel := ""
		if retours != "" {
			rappel = "\n\nRAPPEL DE SES DERNIERS RETOURS :\n" + retours
		}
		err = parler(demandeRelecture + planches.texte + rappel)
		planches.jeter()
		if err != nil {
			break
		}
		if len(d.Plans) == 0 {
			reponse = d.Reponse
			break
		}
		d.Lecons = lecons
		if verifier(e, voix, d) != nil {
			break
		}
		nouvelle, err := realiser(ctx, e, voix, d, version)
		if err != nil {
			break
		}
		bonne, reponse, duree = d, d.Reponse, nouvelle
	}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	bonne.Reponse, bonne.Lecons = reponse, lecons
	brut, _ := json.MarshalIndent(bonne, "", "  ")
	_ = ecrire(filepath.Join(e.Dossier, "montage", fmt.Sprintf("v%d.json", version)), brut)
	texte := fmt.Sprintf("%s\n\nDurée : %.0f secondes.", reponse, duree)
	if err := retenir(lecons); err != nil {
		texte += "\n\nCe que j'ai appris n'a pas pu être noté : " + err.Error()
	} else if len(lecons) > 0 {
		texte += "\n\nJe retiens pour la suite : " + strings.Join(lecons, " ; ")
	}
	return resultatMontage{texte: texte, nouvelle: true}, nil
}

// realiser dessine les animations puis assemble la vidéo.
func realiser(ctx context.Context, e *Episode, voix map[string][]Phrase, d Decoupage, version int) (float64, error) {
	if len(d.Illustrations) > 0 {
		avancer(fmt.Sprintf("dessine %d animation(s)", len(d.Illustrations)))
		if err := dessinerTout(ctx, e, voix, d); err != nil {
			return 0, err
		}
	}
	avancer("assemble la vidéo")
	return assembler(ctx, e, voix, d, version)
}

type planches struct{ texte, dossier string }

func (p planches) jeter() { _ = os.RemoveAll(p.dossier) }

func relire(ctx context.Context, e *Episode, voix map[string][]Phrase, d Decoupage, version int) (planches, error) {
	tmp, err := os.MkdirTemp(filepath.Join(e.Dossier, "montage"), ".relecture-")
	if err != nil {
		return planches{}, err
	}
	p := planches{dossier: tmp}
	p.texte, err = relecture(ctx, e, voix, d, filepath.Join(e.Dossier, "montage", fmt.Sprintf("v%d.mp4", version)), tmp)
	if err != nil {
		p.jeter()
	}
	return p, err
}

func demandeMontage(e *Episode, voix map[string][]Phrase, images, retours string) string {
	var b strings.Builder
	b.WriteString("RÉSUMÉ :\n" + e.resume() + "\n\nPRISES PARLÉES :\n")
	for _, f := range e.fichiers("prises") {
		if estEcran(f) && len(voix[f]) > 0 {
			l, h := taille(filepath.Join(e.Dossier, "prises", f))
			fmt.Fprintf(&b, "\n%s : ENREGISTREMENT D'ÉCRAN (%dx%d) ; on entend la voix du PC, pas la sienne\n", f, l, h)
		} else if len(voix[f]) == 0 {
			fmt.Fprintf(&b, "\n%s : sans parole, utilisable comme image « prises/%s »\n", f, f)
			continue
		} else {
			fmt.Fprintf(&b, "\n%s\n", f)
		}
		for i, p := range voix[f] {
			fmt.Fprintf(&b, "%d. (%.1f s) %s\n", i+1, p.Fin-p.Debut, p.texte())
		}
	}
	b.WriteString("\nIMAGES DISPONIBLES, avec la vue à ouvrir avec Read :\n" + images + "\n")
	b.WriteString("\nSONS DISPONIBLES :\n" + texteSons() + "\n")
	if len(e.Echanges) > 0 {
		b.WriteString("\nVOS ÉCHANGES DEPUIS LE DÉBUT :\n")
		for _, r := range e.Echanges {
			b.WriteString(map[bool]string{true: "Lui : ", false: "Toi : "}[r.DeMoi] + r.Texte + "\n")
		}
	}
	if e.Version > 0 {
		avant, _ := os.ReadFile(filepath.Join(e.Dossier, "montage", fmt.Sprintf("v%d.json", e.Version)))
		b.WriteString("\nTA VERSION PRÉCÉDENTE :\n" + string(avant))
	}
	if retours != "" {
		b.WriteString("\n\nSES RETOURS, à appliquer partout où ils valent :\n" + retours)
	}
	return b.String()
}

func verifier(e *Episode, voix map[string][]Phrase, d Decoupage) error {
	if len(d.Plans) == 0 {
		return fmt.Errorf("aucun plan")
	}
	permises := map[string]bool{"": true}
	for _, s := range []string{"images", "prises"} {
		for _, f := range e.fichiers(s) {
			permises[s+"/"+f] = true
		}
	}
	for _, i := range d.Illustrations {
		if !nomIllustration.MatchString(i.Nom) {
			return fmt.Errorf("nom d'illustration « %s » : minuscules, chiffres et tirets seulement", i.Nom)
		}
		permises["images/"+i.Nom+".html"] = true
	}
	for i, p := range d.Plans {
		if len(p.Phrases) == 0 {
			return fmt.Errorf("plan %d : aucune phrase", i+1)
		}
		for _, n := range p.Phrases {
			if n < 1 || n > len(voix[p.Prise]) {
				return fmt.Errorf("plan %d : la phrase %d de « %s » n'existe pas", i+1, n, p.Prise)
			}
		}
		if p.Vitesse != 0 && (p.Vitesse < 0.9 || p.Vitesse > 1.25) {
			return fmt.Errorf("plan %d : vitesse %.2f, hors de 0.9 à 1.25", i+1, p.Vitesse)
		}
		if _, ok := commencer(voix[p.Prise][p.Phrases[0]-1], p.DebutA); !ok {
			return fmt.Errorf("plan %d : « %s » n'est pas dans la première phrase", i+1, p.DebutA)
		}
		if _, ok := raccourcir(voix[p.Prise][p.Phrases[len(p.Phrases)-1]-1], p.FinApres); !ok {
			return fmt.Errorf("plan %d : « %s » n'est pas dans la dernière phrase", i+1, p.FinApres)
		}
		if !permises[p.Image] {
			return fmt.Errorf("plan %d : l'image « %s » n'existe pas", i+1, p.Image)
		}
		if len(p.Zone) == 0 && len(p.ZoneFin) == 0 {
			continue
		}
		montree := p.Image
		if montree == "" && estEcran(p.Prise) {
			montree = "prises/" + p.Prise
		}
		if montree == "" || estAnimation(montree) {
			return fmt.Errorf("plan %d : une zone ne vaut que pour une image fixe, une vidéo ou un enregistrement d'écran", i+1)
		}
		if len(p.Zone) == 0 {
			return fmt.Errorf("plan %d : zone_fin sans zone", i+1)
		}
		l, h := taille(filepath.Join(e.Dossier, montree))
		for nom, z := range map[string][]int{"zone": p.Zone, "zone_fin": p.ZoneFin} {
			if err := verifierZone(nom, z, l, h); err != nil {
				return fmt.Errorf("plan %d, %s : %w", i+1, montree, err)
			}
		}
	}
	return verifierSons(decouper(e, voix, d), d)
}

// dessinerTout crée les animations demandées, en même temps.
func dessinerTout(ctx context.Context, e *Episode, voix map[string][]Phrase, d Decoupage) error {
	l := decouper(e, voix, d)
	erreurs := make([]error, len(d.Illustrations))
	var groupe sync.WaitGroup
	for n, i := range d.Illustrations {
		var mots strings.Builder
		images := 0
		for _, m := range l {
			if m.source != filepath.Join(e.Dossier, "images", i.Nom+".html") {
				continue
			}
			for _, mot := range m.phrase.Mots {
				fmt.Fprintf(&mots, "%.1f %s\n", float64(images)/ips+max(mot.T-m.debut, 0)/m.vitesse, mot.Texte)
			}
			images += m.images
		}
		if images == 0 {
			continue // demandée mais jamais montrée
		}
		groupe.Add(1)
		go func() {
			defer groupe.Done()
			erreurs[n] = dessiner(ctx, e, i, mots.String(), float64(images)/ips)
		}()
	}
	groupe.Wait()
	return errors.Join(erreurs...)
}

// filmerAnimations rend chaque page .html à la durée totale où on la voit, et
// remplace la source des morceaux par cette vidéo.
func filmerAnimations(ctx context.Context, e *Episode, l []morceau, tmp string) error {
	duree := map[string]int{}
	for _, m := range l {
		if estAnimation(m.source) {
			duree[m.source] += m.images
		}
	}
	for source, images := range duree {
		html, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		video := filepath.Join(tmp, filepath.Base(source)+".mp4")
		if err := filmerPage(ctx, e, string(html), video, images); err != nil {
			return fmt.Errorf("%s : %w", filepath.Base(source), err)
		}
		for i := range l {
			if l[i].source == source {
				l[i].source = video
			}
		}
	}
	return nil
}

// ---- assemblage ------------------------------------------------------------

const ips = 30

// morceau est une phrase à l'écran. Sa durée est un nombre entier d'images, pour
// que le son et l'image ne se décalent jamais.
type morceau struct {
	plan   int
	phrase Phrase
	prise  string
	source string // image montrée, vide pour la prise elle-même
	debut  float64
	images int
	avance int // images déjà montrées de cette source dans le plan, ou dans la vidéo
	total  int // images que la source occupe dans le plan
	zoome  bool

	vitesse float64
	son     string  // son nettoyé de la prise ; vide : celui de la prise
	depart  float64 // seconde où commence la vidéo montrée
	zone    []int   // partie de la vidéo montrée
}

func decouper(e *Episode, voix map[string][]Phrase, d Decoupage) []morceau {
	var l []morceau
	montre := map[string]int{}
	for i, p := range d.Plans {
		premier, dansPlan := len(l), 0
		for j, n := range p.Phrases {
			ph := voix[p.Prise][n-1]
			if j == 0 {
				ph, _ = commencer(ph, p.DebutA)
			}
			if j == len(p.Phrases)-1 {
				ph, _ = raccourcir(ph, p.FinApres)
			}
			// Un peu d'air autour de la voix, sans mordre sur la phrase voisine.
			debut, fin := max(ph.Debut-0.1, 0), ph.Fin+0.16
			m := morceau{plan: i, phrase: ph, prise: filepath.Join(e.Dossier, "prises", p.Prise), debut: debut,
				zoome: j%2 == 1, vitesse: p.Vitesse}
			if m.vitesse == 0 {
				m.vitesse = 1
			}
			m.images = max(int((fin-debut)/m.vitesse*ips+0.5), 2)
			if p.Image != "" {
				m.source = filepath.Join(e.Dossier, p.Image)
				if estVideo(p.Image) {
					m.depart, m.zone = p.Depart, p.Zone
				}
			}
			if p.Image == "" && estEcran(p.Prise) {
				m.zone = p.Zone
			}
			m.avance = dansPlan
			if estVideo(p.Image) || estAnimation(p.Image) {
				m.avance = montre[p.Image]
				if p.Depart > 0 {
					m.avance = dansPlan
				}
				montre[p.Image] += m.images
			}
			dansPlan += m.images
			l = append(l, m)
		}
		for k := premier; k < len(l); k++ {
			l[k].total = dansPlan
		}
	}
	return l
}

// commencer coupe la phrase avant les mots donnés ; faux s'ils n'y sont pas.
func commencer(p Phrase, a string) (Phrase, bool) {
	voulus := strings.Fields(a)
	for i := 0; i+len(voulus) <= len(p.Mots); i++ {
		k := 0
		for k < len(voulus) && nu(p.Mots[i+k].Texte) == nu(voulus[k]) {
			k++
		}
		if k == len(voulus) {
			if i > 0 && k > 0 {
				p.Debut, p.Mots = p.Mots[i].T-0.02, p.Mots[i:]
			}
			return p, true
		}
	}
	return p, len(voulus) == 0
}

// raccourcir coupe la phrase après les mots donnés ; faux s'ils n'y sont pas.
func raccourcir(p Phrase, apres string) (Phrase, bool) {
	voulus := strings.Fields(apres)
	if len(voulus) == 0 {
		return p, true
	}
	for i := len(p.Mots) - len(voulus); i >= 0; i-- {
		k := 0
		for k < len(voulus) && nu(p.Mots[i+k].Texte) == nu(voulus[k]) {
			k++
		}
		if k == len(voulus) {
			if i+k < len(p.Mots) {
				p.Fin = p.Mots[i+k].T - 0.22 // l'instant donné est au cœur du mot suivant, et decouper ajoute 0,16 s
				p.Mots = p.Mots[:i+k]
			}
			return p, true
		}
	}
	return p, false
}

func estVideo(f string) bool {
	switch strings.ToLower(filepath.Ext(f)) {
	case ".mkv", ".mp4", ".mov", ".webm":
		return true
	}
	return false
}

const (
	remplir = "scale=1080:1920:force_original_aspect_ratio=increase:flags=lanczos,crop=1080:1920"
	format  = "fps=30,setsar=1,scale=out_range=tv,format=yuv420p"
)

// cadrer montre une partie d'une vidéo, ou toute la vidéo si zone est vide, dans
// la fenêtre au-dessus des sous-titres.
func cadrer(zone []int) string {
	coupe := ""
	if len(zone) == 4 {
		coupe = fmt.Sprintf("crop=%d:%d:%d:%d,", zone[2], zone[3], zone[0], zone[1])
	}
	return coupe + fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease:flags=lanczos,pad=1080:1920:(ow-iw)/2:%d+(%d-ih)/2:color=0x14151c",
		cadreL, cadreH, cadreY, cadreH)
}

// arguments fabrique la commande qui rend un morceau, image et son.
func (m morceau) arguments(sortie string) []string {
	duree := float64(m.images) / ips
	son := m.son
	if son == "" {
		son = m.prise
	}
	a := []string{"-v", "error", "-ss", fmt.Sprintf("%.3f", m.debut), "-i", son}
	var image string
	switch {
	case m.source == "" && !estVideo(m.prise):
		a = append(a, "-f", "lavfi", "-i", "color=c=0x15151a:s=1080x1920:r=30")
		image = "[1:v]" + format
	case m.source == "" && estEcran(m.prise):
		a = append(a, "-ss", fmt.Sprintf("%.3f", m.debut), "-i", m.prise)
		image = "[1:v]" + cadrer(m.zone) + fmt.Sprintf(",tpad=stop_mode=clone:stop_duration=1,setpts=(PTS-STARTPTS)/%.3f,", m.vitesse) + format
	case m.source == "":
		a = append(a, "-ss", fmt.Sprintf("%.3f", m.debut), "-i", m.prise)
		image = "[1:v]" + remplir
		if m.zoome { // recadrage léger : il cache la coupe entre deux phrases
			image += ",crop=iw/1.1:ih/1.1:(iw-ow)/2:(ih-oh)*0.4,scale=1080:1920:flags=lanczos"
		}
		image += fmt.Sprintf(",setpts=(PTS-STARTPTS)/%.3f,", m.vitesse) + format
	case estVideo(m.source):
		depart := m.depart + float64(m.avance)/ips
		if filepath.Base(filepath.Dir(m.source)) == "prises" && !estEcran(m.source) {
			depart += 4 // le compte à rebours
		}
		a = append(a, "-stream_loop", "-1", "-ss", fmt.Sprintf("%.3f", depart), "-i", m.source)
		image = "[1:v]" + remplir + "," + format
		if len(m.zone) == 4 || estEcran(m.source) {
			image = "[1:v]" + cadrer(m.zone) + "," + format
		}
	default:
		// Capture entière au-dessus des sous-titres, sur la couleur de son coin,
		// avec un zoom lent et continu.
		a = append(a, "-i", m.source)
		image = fmt.Sprintf("[1:v]format=rgb24,split[x][y];"+
			"[x]crop=8:8:0:0,scale=2160:3840:flags=neighbor[fond];"+
			"[y]scale=2040:2260:force_original_aspect_ratio=decrease:flags=lanczos[net];"+
			"[fond][net]overlay=(W-w)/2:380+(2260-h)/2:format=gbrp,zoompan=z='1+0.05*(on+%d)/%d':x='(iw-iw/zoom)/2':y='(ih-ih/zoom)*0.4':d=%d:s=1080x1920:fps=30,%s",
			m.avance, max(m.total, 1), m.images, format)
	}
	piste := fmt.Sprintf("[0:a]aresample=48000,aformat=channel_layouts=mono,atempo=%.3f,apad,atrim=duration=%.4f,afade=t=in:d=0.02,afade=t=out:st=%.4f:d=0.04[a]", m.vitesse, duree, duree-0.04)
	return append(a, "-filter_complex", image+"[v];"+piste, "-map", "[v]", "-map", "[a]",
		"-frames:v", fmt.Sprint(m.images), "-t", fmt.Sprintf("%.4f", duree),
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "12", "-c:a", "pcm_s16le", "-ar", "48000", sortie)
}

func assembler(ctx context.Context, e *Episode, voix map[string][]Phrase, d Decoupage, version int) (float64, error) {
	dossier := filepath.Join(e.Dossier, "montage")
	tmp, err := os.MkdirTemp(dossier, ".morceaux-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	l := decouper(e, voix, d)
	for i, m := range l {
		prise := d.Plans[m.plan].Prise
		if !estEcran(prise) { // le son du PC n'a pas de bruit de fond
			if l[i].son, err = sonNet(ctx, e, prise, voix[prise]); err != nil {
				return 0, err
			}
		}
		p := d.Plans[m.plan]
		if len(p.Zone) != 4 || p.Image == "" || estVideo(p.Image) {
			continue
		}
		page := filepath.Join(tmp, fmt.Sprintf("zoom-%d.html", m.plan))
		if l[i].source = page; i == 0 || l[i-1].plan != m.plan {
			larg, haut := taille(filepath.Join(e.Dossier, p.Image))
			if err := os.WriteFile(page, []byte(htmlZoom(p.Image, larg, haut, p.Zone, p.ZoneFin)), 0o644); err != nil {
				return 0, err
			}
		}
	}
	if err := filmerAnimations(ctx, e, l, tmp); err != nil {
		return 0, err
	}
	erreurs := make([]error, len(l))
	places := make(chan struct{}, 3)
	var groupe sync.WaitGroup
	for i, m := range l {
		groupe.Add(1)
		go func() {
			defer groupe.Done()
			places <- struct{}{}
			defer func() { <-places }()
			_, erreurs[i] = commandeFfmpeg(ctx, m.arguments(filepath.Join(tmp, fmt.Sprintf("%03d.mkv", i)))...)
		}()
	}
	groupe.Wait()
	var liste strings.Builder
	images := 0
	for i, m := range l {
		if erreurs[i] != nil {
			return 0, erreurs[i]
		}
		fmt.Fprintf(&liste, "file '%03d.mkv'\n", i)
		images += m.images
	}
	if err := os.WriteFile(filepath.Join(tmp, "liste.txt"), []byte(liste.String()), 0o644); err != nil {
		return 0, err
	}
	// Le chemin du fichier .ass passe dans un filtre : un nom simple, sans rien à échapper.
	ass := filepath.Join(tmp, "s.ass")
	if err := os.WriteFile(ass, []byte(sousTitres(l, d)), 0o644); err != nil {
		return 0, err
	}
	relatif := strings.NewReplacer(`\`, `\\`, `'`, `\'`, ":", `\:`, ",", `\,`).Replace(ass)
	sortie := filepath.Join(dossier, fmt.Sprintf("v%d.mp4", version))
	provisoire := filepath.Join(tmp, "video.mp4")
	sons, mix := mixage(l, d, float64(images)/ips)
	filtre := "[0:v]subtitles=filename=" + relatif + "[v];" +
		"[0:a]acompressor=threshold=-24dB:ratio=3:attack=8:release=120:makeup=4,loudnorm=I=-14:TP=-1.5:LRA=9,aresample=48000,aformat=channel_layouts=stereo[voix];" + mix
	rendre := func(encodeur ...string) error {
		a := append(append([]string{"-v", "error", "-f", "concat", "-safe", "0", "-i", filepath.Join(tmp, "liste.txt")}, sons...),
			"-filter_complex", filtre, "-map", "[v]", "-map", "[a]")
		a = append(a, encodeur...)
		_, err := commandeFfmpeg(ctx, append(a, "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "192k", "-ac", "2", "-movflags", "+faststart", provisoire)...)
		return err
	}
	if rendre("-c:v", "h264_nvenc", "-preset", "p5", "-rc", "vbr", "-cq", "21", "-b:v", "0") != nil { // pas de carte NVIDIA, ou mémoire pleine
		if err := rendre("-c:v", "libx264", "-preset", "veryfast", "-crf", "19"); err != nil {
			return 0, err
		}
	}
	return float64(images) / ips, os.Rename(provisoire, sortie)
}

// ---- sous-titres -----------------------------------------------------------

const enteteAss = `[Script Info]
ScriptType: v4.00+
PlayResX: 1080
PlayResY: 1920
WrapStyle: 0

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, OutlineColour, BackColour, Bold, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV
Style: Voix,Montserrat,88,&H00FFFFFF,&H00101010,&H80000000,-1,1,6,2,2,90,90,470
Style: Grand,Montserrat,112,&H00FFFFFF,&H00101010,&H80000000,-1,1,0,0,5,90,90,0
Style: Titre,Montserrat,58,&H00FFFFFF,&H00303030,&H00303030,-1,3,18,0,8,90,90,110

[Events]
Format: Layer, Start, End, Style, Text
`

func sousTitres(l []morceau, d Decoupage) string {
	type ligne struct {
		debut, fin   float64
		style, texte string
	}
	var lignes []ligne
	t := 0.0
	var depart float64
	for i, m := range l {
		plan := d.Plans[m.plan]
		duree := float64(m.images) / ips
		if i == 0 || l[i-1].plan != m.plan {
			depart = t
		}
		if plan.SousTitre == "" {
			style := "Voix"
			if m.source == "" && !estVideo(m.prise) {
				style = "Grand"
			}
			groupes := grouper(corriger(m.phrase.Mots, d.Corrections))
			for g, mots := range groupes {
				debut, fin := t, t+duree
				if g > 0 {
					debut = t + max((mots[0].T-0.08-m.debut)/m.vitesse, 0)
				}
				if g+1 < len(groupes) {
					fin = t + max((groupes[g+1][0].T-0.08-m.debut)/m.vitesse, 0)
				}
				if fin > debut {
					lignes = append(lignes, ligne{debut, fin, style, Phrase{Mots: mots}.texte()})
				}
			}
		}
		t += duree
		if i+1 < len(l) && l[i+1].plan == m.plan {
			continue
		}
		if plan.SousTitre != "" {
			lignes = append(lignes, ligne{depart, t, "Voix", plan.SousTitre})
		}
		if plan.Titre != "" {
			lignes = append(lignes, ligne{depart, t, "Titre", plan.Titre})
		}
	}
	sort.SliceStable(lignes, func(i, j int) bool { return lignes[i].debut < lignes[j].debut })
	var b strings.Builder
	b.WriteString(enteteAss)
	for _, x := range lignes {
		texte := strings.NewReplacer("{", "(", "}", ")", `\`, "/", "\n", " ").Replace(x.texte)
		fmt.Fprintf(&b, "Dialogue: 0,%s,%s,%s,%s\n", horodate(x.debut), horodate(x.fin), x.style, texte)
	}
	return b.String()
}

func horodate(t float64) string {
	c := int(t*100 + 0.5)
	return fmt.Sprintf("%d:%02d:%02d.%02d", c/360000, c/6000%60, c/100%60, c%100)
}

// grouper fait des sous-titres courts, coupés à la ponctuation.
func grouper(mots []Mot) [][]Mot {
	var res [][]Mot
	taille := 0
	for _, m := range mots {
		n := utf8.RuneCountInString(m.Texte)
		if k := len(res); k > 0 && taille+1+n <= 22 && !strings.ContainsAny(res[k-1][len(res[k-1])-1].Texte, ".,?!:;") {
			res[k-1] = append(res[k-1], m)
			taille += 1 + n
			continue
		}
		res = append(res, []Mot{m})
		taille = n
	}
	return res
}

// nu est le mot sans ponctuation ni majuscule, pour comparer.
func nu(s string) string { return strings.ToLower(strings.Trim(s, ".,?!:;…«»\" ")) }

// corriger remplace une suite de mots mal transcrite par la bonne, en gardant
// l'instant du premier mot et la ponctuation finale.
func corriger(mots []Mot, corrections []Correction) []Mot {
	for _, c := range corrections {
		lu := strings.Fields(c.Lu)
		if len(lu) == 0 || strings.TrimSpace(c.Juste) == "" {
			continue
		}
		var res []Mot
		for i := 0; i < len(mots); {
			k := 0
			for k < len(lu) && i+k < len(mots) && nu(mots[i+k].Texte) == nu(lu[k]) {
				k++
			}
			if k < len(lu) {
				res = append(res, mots[i])
				i++
				continue
			}
			dernier := mots[i+k-1].Texte
			fin := dernier[len(strings.TrimRight(dernier, ".,?!:;…")):]
			res = append(res, Mot{mots[i].T, strings.TrimRight(strings.TrimSpace(c.Juste), ".,?!:;…") + fin})
			i += k
		}
		mots = res
	}
	return mots
}

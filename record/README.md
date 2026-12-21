# claude-record

Un réalisateur à côté de toi pendant que tu travailles avec Claude Code, du carnet d'idées à la vidéo validée.

```bash
./install.sh --record   # à la racine du dépôt
claude-record
```

| Étape | Ce qui se passe |
|---|---|
| 1 Carnet | tu travailles ; à la fin, `n` analyse toute la session en un seul appel et note les idées |
| 2 Résumé | il te rend un court résumé de ta session, sans script ; tu racontes avec tes mots |
| 3 Tournage | tu filmes à la webcam (`f`) ou tu déposes tes fichiers dans `prises/` ; le réalisateur prépare les visuels (`v`) ; la liste se coche |
| 4 Montage | il regarde tes images, te pose ses questions, monte, se relit et se corrige ; tu donnes tes retours, il recommence |
| 5 Validé | il prépare la description et la miniature ; rien n'est publié |

`tab` et `maj+tab` changent d'étape. La souris marche aussi. Claude n'est appelé que dans les étapes 1 et 2, au montage, à la validation, et au tournage quand tu demandes des visuels.

## Le carnet

Pendant que tu travailles, rien n'est envoyé à Claude : Claude Code garde déjà l'historique de la session. `a` note une idée. `c` attend ta prochaine capture d'écran : fais-la avec ton raccourci habituel, l'outil la prend dans le presse-papiers et la range dans `images/` (`c` encore une fois annule). Le raccourci doit donc copier l'image. À la fin, `n` envoie tes messages, les échecs et la réponse finale de chaque échange (jusqu'au premier `---`). Les captures sont rattachées aux idées d'après leur heure. Tu peux relancer `n` plus tard : seule la suite est lue.

Claude Code efface ses vieux historiques (30 jours par défaut) : lance l'analyse avant.

## Filmer

`f` ouvre le cadrage : rien n'est enregistré avant `entrée`, puis trois secondes de compte à rebours. L'aperçu est en miroir et montre le cadre vertical du montage ; `v` le masque pendant la prise. `m` change de micro, `+` et `-` règlent son volume, `r` redresse l'image si la webcam est posée sur le côté. Les voix off (nom qui contient « voix ») sont filmées aussi : le montage revient brièvement sur ton visage entre deux images. Sans webcam, elles n'enregistrent que le son.

Refaire une prise garde la précédente dans `prises/anciennes/`. Les réglages sont dans `~/.config/claude-record.json`.

## Filmer l'écran

Au tournage, `s` enregistre l'écran et le son du PC : une démonstration, ou une réponse lue par claude-voix. Clique une fenêtre, ou trace une zone ; le cadre reste au même endroit de l'écran, même si tu changes d'espace de travail. `s` arrête. Le fichier va dans `prises/` (`ecran-HHMMSS.mkv`).

Si on y parle, le montage transcrit cette voix, la sous-titre et la garde avec son image. Sinon, il s'en sert d'image sous ta voix. Ton micro n'est pas enregistré, mais tout ce qui sort du PC l'est, musique et notifications comprises.

## Les visuels

Au tournage, `v` demande au réalisateur ce qui manque à l'image pour les passages en voix off. Il dessine jusqu'à trois animations, et ajoute à la liste les vraies captures d'écran que tu dois faire : choisis-en une, `c`, puis ta capture habituelle. `entrée` montre un visuel, `r` en demande un nouveau ou un changement. Le montage s'en sert ensuite, recalés sur ta vraie voix.

## Le montage

1. `whisper-server` (whisper.cpp) transcrit chaque prise sur ta machine, mot par mot. Le résultat est gardé tant que la prise ne change pas.
2. Claude reçoit le texte et ouvre tes images et des instants de tes prises (copies graduées dans `montage/vues/`). Il réfléchit, puis rend un découpage : quelles phrases, dans quel ordre, avec quelle partie de quelle image. Il est gardé dans `montage/vN.json`.
   Si un vrai choix te revient (telle capture ou telle autre, une animation ou une vidéo de toi), il te pose d'abord jusqu'à quatre questions : `r` pour répondre, `o` pour voir les images proposées, `i` pour en ajouter, `m` pour le laisser décider.
3. S'il manque une image, Claude dessine une animation : une page HTML rangée dans `images/`, qu'un Chromium sans fenêtre et sans réseau filme image par image. Il regarde ensuite six instants du résultat et se corrige. Tu peux demander des changements dans tes retours, ou déposer tes propres images et vidéos dans `images/`.
4. Le programme retire les silences, recadre en vertical, zoome dans les captures, ajoute les sous-titres et règle le son. Il pose sous la voix la musique et les bruitages choisis par Claude dans ta bibliothèque de sons (voir plus bas), et baisse la musique quand tu parles. Le bruit de fond est appris pendant le compte à rebours, puis retiré : reste silencieux à ce moment-là.
5. Claude regarde la vidéo montée, trois instants par plan, la critique avec tes retours en tête, et la corrige jusqu'à deux fois avant de te la donner.

Un montage est donc long et consomme bien plus qu'un simple appel. Le modèle est Opus ; `claude-record -modele sonnet` pour dépenser moins.

Tu peux donc te reprendre autant de fois que tu veux dans une prise. L'outil cherche `whisper-server` dans le `PATH` puis dans `~/dev/outils/local-ai` ; sinon, indique `whisper` et `modele_whisper` dans `~/.config/claude-record.json`.

## Une fois validé

Valider la vidéo lance la préparation de ce qui manque. La liste a trois lignes :

- **Vidéo** : `entrée` la regarde.
- **Description** : un titre, un texte et des mots-clés. `entrée` copie, `e` modifie, `r` demande un changement.
- **Miniature** : Claude propose trois idées, sans rien dessiner. Choisis avec `1`, `2` ou `3` (`r` pour d'autres idées). Il te dit alors quelles photos aideraient : fais-les si tu veux et dépose-les dans `photos/` (`p`, en JPG ou PNG). `entrée` lance le dessin. Tes photos passent d'abord ; sinon ton visage vient de tes prises, si l'idée en a besoin, et il dessine le reste. Le détourage se fait sur ta machine. Ensuite `r` demande un changement, `i` revient aux idées.

Refaire garde la version d'avant (`-precedente`). Le détourage passe par `uv`, qui télécharge l'outil et son modèle la première fois ; sans `uv`, la photo est utilisée telle quelle.

## Un épisode

Un dossier dans `~/Videos/montage` : `episode.json` (état), `carnet.md` (copie lisible), `resume.md` et `description.md` (modifiables à la main), `images/`, `prises/`, `photos/` (pour la miniature), `montage/`.

Sur l'accueil, `d` deux fois met un épisode entier à la corbeille du bureau ; on peut l'y récupérer.

## Tes consignes

Écris dans `~/.claude/realisateur.md` à qui tu parles, ton objectif et ce que tu ne veux pas montrer. Le fichier est facultatif, relu à chaque appel, et ne fait pas partie du dépôt.

Le réalisateur apprend aussi au fil des épisodes. De tes réponses et de tes retours, il tire ce qui vaudra pour la suite (« musique posée plutôt que joyeuse ») et l'ajoute à `~/.claude/realisateur-appris.md`, relu à chaque appel. Il le dit à la fin de son compte rendu. Le fichier est à toi : corrige ou efface une ligne quand tu veux. Tant qu'il ne connaît pas ton goût pour le son, il te le demande.

## Les sons

Une bibliothèque commune à tous les épisodes, dans `~/Videos/montage/sons` :

- `musiques/` : des fonds sans paroles, en `.wav`, vers -19 LUFS. Ils tournent en boucle si la vidéo est plus longue.
- `bruitages/` : des sons courts en `.wav`, déjà à leur niveau les uns par rapport aux autres.
- `sons.md` : une ligne par son, « nom : ce que c'est, quand il sert ». C'est ce que Claude lit pour choisir.

Ajoute un son en déposant le fichier et sa ligne. Pour la ranger ailleurs, sur un disque réseau par exemple, indique `sons` dans `~/.config/claude-record.json`. Sans bibliothèque, les vidéos restent sans musique.

Claude choisit la musique, son volume et le plan où elle s'arrête. Chaque bruitage est accroché à un mot dit ou à un instant d'un plan. Il ne peut pas les écouter : dis-lui ce qui est trop fort.

## Le code

| Fichier | Rôle |
|---|---|
| `consignes.md` | les règles générales du réalisateur (recompiler après modification) |
| `claude.go` | les appels à `claude -p` et la consigne de chaque étape |
| `suivi.go` | lecture de l'historique de Claude Code, captures |
| `filmer.go`, `ecran_film.go` | la webcam, le micro, l'aperçu et leur écran |
| `capture_ecran.go` | l'enregistrement de l'écran et du son du PC |
| `paroles.go` | la transcription des prises, découpée aux silences |
| `regard.go` | ce que Claude regarde, ses questions, le zoom et le nettoyage du son |
| `montage.go` | le découpage demandé à Claude, les coupes et les sous-titres |
| `son.go` | la bibliothèque de sons, le mixage sous la voix, et ce qu'il apprend de tes goûts |
| `illustrations.go`, `chrome.go` | les animations, et le navigateur qui les filme |
| `visuels.go` | les visuels préparés au tournage, et la liste de cette étape |
| `publication.go` | l'étape Validé : la description et la miniature |
| `episode.go` | les fichiers d'un épisode |
| `tui.go` | l'interface |

Prévu pour Linux avec Hyprland (`hyprctl` ; captures : `wl-paste` et `wl-copy` ; écran : `wf-recorder` et `slurp`). Il faut Go, `claude`, `ffmpeg` (version complète pour les vidéos de téléphone), `mpv`, `pactl`, `whisper-server` et un Chromium ; `uv` pour détourer la miniature.

Claude rend du texte, et le programme fait le reste. Son seul outil est la lecture de fichiers, pour regarder les images, les animations et la vidéo montée.

# Idée : une vraie voix pour Claude Code avec Cornelius ou Alfred

> Note du 2026-11-02 — **à étudier, rien n'est décidé.** But : remplacer la lecture actuelle (plugin `tts` + Piper, lecture des réponses une par une) par une conversation à la voix, plus naturelle.

## L'idée

[Cornelius](https://github.com/lfpoulain/Cornelius) (miroir conversationnel) et son fork [Alfred](https://github.com/lorloop/Alfred) (même chose, voix 100 % locale) savent déjà écouter, comprendre et parler en français. Le pont [cornelius-claude](https://github.com/Rev0li/cornelius-claude) leur fait confier des tâches à Claude Code, qui travaille dans un terminal visible.

Question : peut-on aller jusqu'à **discuter avec Claude Code à la voix** par ce biais, et abandonner ce dépôt ?

## Ce qu'on gagnerait
- Écoute (Whisper) + voix (Piper) déjà intégrées, avec mot d'appel, interruption, gestion de l'écho.
- Avec Alfred : rien en ligne pour la voix, pas de frais d'API.
- Un terminal visible pour suivre le travail, au lieu d'une lecture de chaque réponse.

## Ce qui reste à évaluer (complexité)
1. **Qui parle ?** Aujourd'hui le modèle de Cornelius / Alfred discute et **délègue** à Claude : on entend un résumé, pas Claude lui-même. Faire parler Claude directement demanderait un fournisseur de conversation « Claude Code » dans Alfred (`VoiceProviderAdapter`, `server/voice/`) : gros morceau, dans le cœur du fork.
2. **Délai.** Une tâche Claude prend des secondes à des minutes : OK pour « fais ça », moins pour une discussion. Mesurer un aller-retour réel.
3. **Lecture des réponses longues.** Le plugin actuel lit tout ; le pont ne rend qu'un résumé court. Faut-il un mode « lis-moi la réponse complète » ?
4. **Garder les deux ?** Plugin `tts` pour le travail au clavier, Alfred pour la voix main libre : à comparer à l'usage.
5. **Matériel.** Alfred local = modèle de langage + Whisper + Piper sur la même machine (mesures en cours sur GTX 1060 6 Go, voir l'issue Rev0li/cornelius-claude#20).

## Prochaine étape
Une fois le pont branché sur Alfred (ticket CC-04 de cornelius-claude), essayer une vraie session de travail à la voix et noter ce qui manque par rapport à ce plugin.

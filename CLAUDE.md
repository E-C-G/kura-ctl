# CLAUDE.md

kura-ctl est la console locale de l'éditeur pour les sauvegardes [Kura](https://github.com/E-C-G/kura-agent). Elle lit le compte Wasabi, montre par client et par bucket l'espace, le coût estimé et les écarts au modèle de réglages, corrige ces réglages, crée les buckets et la clé limitée de chaque poste, et prépare le paquet `.kura` et le kit d'installation du poste. Binaire Go unique, sans CGO, pour Windows, macOS et Linux ; serveur web local ouvert dans le navigateur.

Le README est la documentation utilisateur de référence (comportements, stratégies IAM, sécurité) : le lire avant de toucher à une fonction, et le mettre à jour dans le même changement.

## Commandes

```sh
go test ./...                       # pilote SQLite de production (modernc, sans CGO)
go test -tags mattn ./internal/store/   # variante mattn/go-sqlite3 (CGO)
go run ./cmd/kura-ctl --data ./tmp  # lancer la console avec une base jetable
```

Avant de pousser, reproduire la CI (`.github/workflows/ci.yml`) :

```sh
go mod tidy -diff && go mod verify
gofmt -l .                          # doit être vide
go vet ./... && go vet -tags mattn ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go vet ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
go test -race -count=1 ./...
```

Essai dans un vrai navigateur (Chromium et Playwright), sur un compte Wasabi factice :

```sh
KURA_E2E=/tmp/kura-e2e go test -count=1 -run TestServeForBrowser ./internal/web/ &
node scripts/e2e-browser.js /tmp/kura-e2e
```

## Arborescence

| Paquet | Rôle |
|---|---|
| `cmd/kura-ctl` | point d'entrée, options (`--data`, `--port`, `--plain-host`, `--reset`…), sous-commande `report` (rapport mensuel sans ouvrir la console), version injectée par `-ldflags -X main.version` |
| `internal/secrets` | mot de passe maître ; clé d'administration Wasabi chiffrée (AES-256-GCM, PBKDF2) dans le trousseau du système |
| `internal/store` | base SQLite : clients, buckets, usage quotidien, clés des postes, clés publiques de signature des certificats de PRA (`poste_signing_keys`), certificats importés (`pra_certificates`), configurations des postes, journal d'audit ; migrations |
| `internal/wasabi` | client S3, IAM et API Stats ; modèle de réglages, audit des écarts, écritures, création de bucket |
| `internal/jobs` | relevés des réglages et de l'usage, actualisation quotidienne, synthèse et alertes |
| `internal/poste` | `config.yaml` du poste : modèles par système, vérification par le code de kura-agent puis par les règles de la console |
| `internal/fiche` | fiche de restauration (EVO-07) et consigne de garde des clés : document commun au HTML, au Markdown et au PDF (recueil par client), empreintes pour « à réimprimer », commandes par système rejouées contre l'analyseur de `kura-agent restore` et `import` de la série importée, fichiers témoins age |
| `internal/pdf` | écriture de PDF simples sans dépendance : A4, polices standard (Helvetica, Courier), texte WinAnsi, lignes brisées, images PNG ou JPEG (logo) décodées par la bibliothèque standard, fichiers joints (`Attach`, `EmbeddedFiles`) ; largeurs Adobe générées dans `widths.go` |
| `internal/rapport` | rapport mensuel par client (EVO-13) : chiffres du mois depuis la base (volumes, activité, protection, sauvegardes réussies, dernier test de restauration d'après les certificats de PRA importés, montant au prix de vente, coût Wasabi), document `fiche.Doc` en version client ou interne, en-tête de l'entreprise, PDF, zip du mois, `report_issued` ; partagé par la console et `kura-ctl report` |
| `internal/healthchecks` | client de l'API v3 de healthchecks (EVO-05) avec une clé en lecture seule : liste des checks, refus d'une clé qui donne `uuid` ou `ping_url`, HTTPS seulement ; le relevé (`jobs.PollHC`) lie les postes par le `unique_key`, enregistre l'état et les jours relevés (`hc_days`, jours de Paris, lus par `Store.HCSuccessDays` pour le rapport mensuel) ; `jobs.PollHCFlips` garde les changements d'état (`hc_flips`) |
| `internal/certificat` | vérification d'un certificat de PRA avant import (EVO-22) : format et signature par `pkg/pra` de kura-agent, clé du poste en service à la date du test et non révoquée, bucket et poste, test unique, date ; seuil « trop ancien » ; document `fiche.Doc` du PDF (mention imposée, encadré « Vérification », certificat signé joint) ; partagé par la console et le rapport mensuel |
| `internal/kit` | kit zip (Windows, Ubuntu) : kura-agent de la série importée, CLI AWS, paquet, `LISEZMOI.txt` ; cache dans `<données>/kit` |
| `internal/web` | serveur local, session, pages ; gabarits et fichiers statiques embarqués (`//go:embed`), htmx et Chart.js |

## Règles à ne pas casser

**Écritures chez Wasabi.** Toute écriture suit le même circuit : aperçu de ce qui sera écrit (réglage relu à l'instant), saisie du nom exact du bucket (`confirmed` dans `internal/web/admin.go`), écriture, relecture chez Wasabi, ligne au journal d'audit. Si le réglage a changé entre l'aperçu et la confirmation, l'écriture est refusée. Une écriture remplace le réglage entier : l'ancien va au journal. Une nouvelle action d'écriture reprend ce circuit, sans raccourci.

**Droits de la console.** Elle n'agit que sur les utilisateurs `kura-*` et jamais sur `kura-ctl*` (refus explicite dans la stratégie `kura-ctl-admin`). Elle ne lit jamais le contenu des sauvegardes (`GetObject`, `ListBucket`) et ne supprime ni bucket ni version. Une nouvelle action Wasabi demande d'ajouter l'action à la stratégie `kura-ctl-admin` du README, avec la note de mise à jour pour les stratégies existantes. Une permission manquante s'affiche « lecture refusée », jamais comme un faux écart ; un réglage illisible garde le dernier écart connu et devient lui-même une alerte.

**healthchecks.** La console ne fait que lire (clé API en lecture seule, chiffrée dans le coffre avec la clé d'administration, `secrets.Keys.Healthchecks`) : jamais de ping, ni d'URL de ping ou d'UUID de check stockés, seulement le `unique_key`. Une réponse qui contient `ping_url` ou `uuid` est refusée à l'enregistrement et arrête les relevés. Un poste sans check lié ou en webhook est « non suivi », jamais « OK ». Le faux serveur des tests est `fakeHC` (`internal/web/healthchecks_test.go`).

**Secrets.** La base ne contient aucun secret : la configuration d'un poste ne référence ses secrets que par `credential:<nom>`, et tout secret en clair y est refusé. Les secrets (clé du poste, mots de passe des bases, URL de ping) ne vivent que dans le paquet `.kura` chiffré : mot de passe affiché une fois, téléchargement unique dans les 30 minutes, ouverture sur le poste pendant 72 heures ; la console ne les garde pas. Seules des clés publiques de chiffrement sont acceptées (clé privée gpg ou identité age refusées). Aucun secret dans un journal, un message d'erreur ou le journal d'audit. La clé de signature des certificats de PRA (EVO-22) est tirée par la console et ne part que dans le paquet ; la base n'en garde que la clé publique et l'empreinte (`internal/web/signing.go`).

**Clés des postes.** Un utilisateur `kura-<bucket>` par bucket. La confirmation d'installation ne désactive que les clés créées par la console **avant** celle confirmée, jamais une plus récente, et seulement avec une preuve (date de dernière utilisation chez Wasabi, ou case « vérifié sur le poste ») ; le journal note la preuve retenue.

**Base SQLite.** Le schéma évolue par ajout d'une entrée à la fin de `migrations` dans `internal/store/store.go`, jamais en modifiant une migration existante ; une base plus récente que la console est refusée. Le journal d'audit est en ajout seul (déclencheurs `audit_no_update`, `audit_no_delete`) : ne jamais le contourner. Le code doit tourner avec les deux pilotes (modernc par défaut, `-tags mattn`).

**Lien avec kura-agent.** La console importe `github.com/E-C-G/kura-agent/pkg/config` et `pkg/pack` pour vérifier les configurations et écrire les paquets avec le code même de l'agent. Le kit livre la dernière release de la **série** importée (`AgentSeries` dans `internal/kit/kit.go`), jamais une série plus récente. Pour monter de version de kura-agent : `go get github.com/E-C-G/kura-agent@vX.Y.Z`, `go mod tidy`, mettre à jour `AgentSeries` (le test `TestAgentSeriesMatchesGoMod` le vérifie) et les mentions de série du README ; reprendre les nouveautés de configuration dans `internal/poste` (règles par système, modèle de départ commenté) et dans la page du poste. Le test `TestAgentCommandsAccepted` (`internal/fiche`) rejoue les commandes de la fiche de restauration contre les options de `restore` et `import` de la série : s'il signale des règles changées, recopier le switch de `runRestore` et mettre à jour `restoreRulesSHA`. Le test `TestAgentFormats` (`internal/kit`) compare les champs des formats lus ou écrits par la console (`config.Config`, `pack.Contents`, `pra.Payload`…) à `internal/kit/testdata/agent-formats.txt` : pour chaque champ signalé, le reprendre (modèle de départ et règles de `internal/poste`, page et PDF du certificat, rapport mensuel) ou décider de l'ignorer, puis `go test ./internal/kit -run TestAgentFormats -update-formats`.

**Ne pas dériver.** Une release de kura-agent est reprise dans la version suivante de kura-ctl, pas plus tard. Dependabot (quotidien) ouvre la PR de montée ; le workflow « Nouvelle version » avertit, sans bloquer, quand une série plus récente que `AgentSeries` est publiée ; la console signale un certificat produit par un kura-agent plus récent qu'elle (`certificat.AgentAhead`).

**Sécurité web.** Écoute sur `127.0.0.1` seulement, contrôle de l'en-tête `Host`, nom d'hôte aléatoire `kura-<aléa>.localhost` ; une seule session (cookie `HttpOnly`, `SameSite=Strict`), jeton anti-CSRF sur chaque formulaire, contrôle de l'origine ; politique de sécurité du contenu stricte (`script-src 'self'; style-src 'self'`, posée dans `internal/web/server.go` et vérifiée par les tests) : tout JavaScript va dans `internal/web/static/app.js` et tout style dans `app.css`, sans attribut `on…=`, `style=` ni balise `<script>` ou `<style>` en ligne dans les gabarits. Verrouillage après 30 minutes : les tâches en cours sont annulées.

**Plateformes.** Pas de CGO dans les binaires publiés. Le code compile et passe `go vet` pour Windows, macOS et Linux ; la CI lance aussi les tests sur Windows et macOS (trousseau, chemins). Penser aux chemins Windows (`D:/…`, `\\nas\…`) dans les règles des postes.

## Tests

- Aucun test ne touche le réseau : Wasabi, IAM, l'API Stats et GitHub sont simulés par des serveurs `httptest` (`fakeS3`, `fakeIAM` dans `internal/wasabi`, `fakeGitHub` dans `internal/kit`, `fakeAccount` et `newHarness` dans `internal/web`). Étendre ces faux plutôt que d'en créer de nouveaux.
- Une écriture chez Wasabi se teste avec son aperçu, la confirmation refusée, le réglage changé entre aperçu et confirmation, et la ligne d'audit.
- Les tests passent avec `-race`.

## Conventions

- **Français partout** : interface, messages d'erreur, commentaires, README, messages de commit et de PR. Messages d'interface courts et concrets, qui disent ce qui n'a pas été fait et quoi faire.
- Préfixes de commit : `deps:` pour les dépendances, `ci:` pour les workflows (comme Dependabot) ; sinon un titre qui décrit la fonction. Un changement par PR, fusionnée sur `main`.
- Le README avance avec le code : tableau des lots, comportement, stratégies IAM, limites connues.
- Interface (EVO-35) : couleurs seulement dans les variables des blocs `:root` de `app.css` (thème clair, sombre, impression ; `TestCSSColorsOnlyInRoot`), composants communs (`badge`/`pill`, `flash`/`notice`, `write`, boutons) plutôt qu'un style par page ; l'orangé (`--write`, `btn-write`) est réservé aux écritures chez Wasabi.
- Un composant tiers embarqué (fichier dans `internal/web/static`) va dans `THIRD_PARTY_NOTICES.md` avec sa licence.
- La ligne `toolchain` de `go.mod` suit les correctifs de sécurité de Go ; la version de `govulncheck` est épinglée dans `ci.yml` et `release.yml`, à monter ensemble.

## Publication

`release.yml` compile, archive et publie une release GitHub (archives par système et `SHA256SUMS`) quand une étiquette `vX.Y.Z` est poussée. Une session Claude ne peut pas pousser d'étiquette : la publication passe par le workflow « Nouvelle version » (Actions › Run workflow sur `main`, version SemVer supérieure à la dernière), qui attend la CI verte, pose l'étiquette et lance `release.yml`. Le workflow est sur `main` (#17).

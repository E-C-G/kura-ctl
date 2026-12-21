# kura-ctl

Console de l'éditeur pour les sauvegardes [Kura](https://github.com/E-C-G/kura-agent) :
une application locale qui lit le compte Wasabi et montre, pour chaque bucket client,
l'espace utilisé, le coût estimé et l'écart avec le modèle de réglages recommandé,
puis corrige ces réglages, crée la clé limitée de chaque poste et prépare son installation.

| Lot | Contenu | État |
| --- | --- | --- |
| 1 « Observer » | usage, coûts, audit des réglages, journal ; aucune écriture chez Wasabi | **fait** |
| 2 « Sécuriser l'existant » | clé `kura-ctl-admin`, stratégie de bucket, cycle de vie, rétention, clé de poste et paquet `.kura` | **fait** |
| 3 « Préparer les postes » | configuration du poste, paquet d'installation complète, kit zip (kura-agent, CLI AWS) pour Windows, Ubuntu 24.04 et Debian 12 (kura-agent 0.28), rotation guidée | **fait** |
| 4 « Créer proprement » | bucket neuf depuis le modèle, avec Object Lock | **fait** |
| 5 « Préparations » | archives, exports de bases et chiffrement (kura-agent 0.17) vérifiés selon le système du poste, commandes de création du rôle des bases, destinataires du chiffrement | **fait** |
| 5 bis « Volumes Docker » | `docker_volume` (kura-agent 0.18) : postes Ubuntu seulement, coût du gel ou copie non figée signalés, volumes et rechargement sur la page du poste | **fait** |
| 6 « Configuration modifiée sur le poste » | import de la configuration installée sur le poste (différences, confirmation, journal), version du poste suivie, `config apply --expect-sha256` pour y renvoyer une modification | **fait** |
| 6 bis « Bucket supprimé » | retrait du suivi d'un bucket supprimé chez Wasabi (absence vérifiée, clés du poste désactivées d'abord), historique conservé | **fait** |
| EVO-07 « Fiche de restauration » | fiche par poste à imprimer (HTML, Markdown ; français ou anglais), procédures selon la configuration, consigne de garde des clés privées et fichiers témoins age, champs complémentaires du poste, ligne d'audit avec empreinte ; PDF par poste et recueil PDF par client, alerte « à réimprimer » et consigne « à remettre » | **fait** (lots 1 et 2) |
| EVO-05 « État des postes » | dernière sauvegarde de chaque poste lue chez healthchecks avec une clé en lecture seule (clé en lecture et écriture refusée), lien poste–check automatique par le nom du bucket ou choisi sur la page du poste, relevé toutes les 10 minutes, colonne et compteur « en défaut » de la vue d'ensemble, section de la page du poste ; changements d'état gardés sans limite, jours avec une sauvegarde réussie (pour le rapport mensuel), bande des 90 jours, compteur par client | **fait** (lots 1 et 2) |
| EVO-04 « Test de restauration » | section `verify` de kura-agent 0.26 dans le modèle de départ et la page du poste (fréquence, échantillon, bilan dédié ou non), URL de ping du test en `credential:<nom>`, fréquence de chaque poste lisible par la console (`poste.VerifyOf`) ; rubriques `include_machine`, `disk_free_warning`, `history_days` (0.24, 0.25) et `allow_private` (0.28, bilan vers une adresse interne) en exemple dans le modèle | **fait** (lot 4) |
| EVO-13 « Rapport mensuel par client » | PDF par client et par mois (version client ou interne, français ou anglais) : espace sauvegardé et courbe par bucket, activité, protection, dernière fiche remise, montant au prix de vente du client ; coût Wasabi, marge, clés et notes en version interne ; en-tête de l'entreprise avec logo ; zip du mois ; `kura-ctl report` ; sauvegardes réussies par poste (jours avec une réussite, dernière réussite, plus long trou) ; dernier test de restauration par poste d'après les certificats de PRA importés (date, résultat, numéro du certificat, durée, tests du mois, « trop ancien ») | **fait** (lots 1 à 3) |
| EVO-22 « Certificat de PRA » | clé de signature Ed25519 de chaque poste tirée par la console et remise dans le paquet (installation complète, « clé seule » au choix, ou paquet « clé de signature seule »), clé publique seule gardée, remplacement au téléchargement du paquet, révocation ; `verify.certificate` dans le modèle de départ ; import des certificats (fichier déposé ou collé) vérifiés par la console (signature, clé en service, poste, test unique, date), aperçu et confirmation, historique du bucket, alertes « trop ancien » et « aucun certificat » ; PDF de chaque certificat (en-tête de l'entreprise, réglages du bucket, encadré « Vérification ») avec le certificat signé en pièce jointe | **fait** (lots 2 à 4) |
| EVO-35 « Refonte graphique » | identité Kura (logotype, icône d'onglet, couleur pétrole), barre latérale et fil d'Ariane, pastilles d'état et notices communes, boutons qui distinguent lecture et écriture, thème sombre et courbes aux couleurs des variables CSS ; puis vue d'ensemble « cette nuit », page du bucket en onglets, encadrés d'écriture, PDF en couleur | **fait** (lots 1 à 4) |
| EVO-38, EVO-41 « Durcissements » | certificat d'une clé révoquée écarté sur la page du bucket, dans la vue d'ensemble et le rapport mensuel (règle commune, alerte quand il ne reste aucun test valable ou que la seule clé est révoquée) ; filtre des secrets des champs libres renforcé ; client healthchecks sans redirection ni adresse interne ; `report --internal` sous mot de passe maître ; en-têtes de sécurité sur tout refus ; noms de fichiers des certificats assainis ; actions des workflows épinglées | **fait** |

Toute écriture chez Wasabi passe par un aperçu de ce qui sera écrit, la saisie du nom du
bucket, puis une relecture du réglage chez Wasabi ; le résultat va au journal d'audit.

## Ce que fait la console

- **Vue d'ensemble** : bandeau « cette nuit » (postes sauvegardés), liste « À traiter »,
  carte par client, puis par bucket espace facturé, coût mensuel estimé et écarts ; alertes
  (forte croissance sur 7 jours, statistiques non à jour depuis plus de 3 jours, écart
  critique ou important au modèle, réglage illisible). Région, objets et supprimé encore
  facturé sont sur la page de chaque bucket.
- **Import des buckets** : la console liste les buckets du compte ; on rattache
  chacun à un code client (`acme`, proposé à partir du nom `acme-srv01`) et au poste
  sauvegardé.
- **Audit des réglages** : versioning, Object Lock (rétention par défaut),
  cycle de vie (anciennes versions, marqueurs de suppression orphelins, envois
  interrompus), stratégie du bucket. Chaque écart a une gravité et indique s'il
  se corrige maintenant ou seulement à la création du bucket (Object Lock).
- **Historique d'usage** : graphique quotidien par bucket, à partir de l'API Stats
  de Wasabi : 365 jours d'historique à l'import, puis complété à chaque
  déverrouillage (et toutes les 24 h si la console reste ouverte et déverrouillée).
  Les jours où la console est restée fermée sont rattrapés.
- **Journal d'audit** : chaque action (déverrouillage, import, relevé, réglages)
  est consignée dans la base, sans possibilité de modification ni de suppression.
- **Retrait du suivi** d'un bucket supprimé chez Wasabi (voir plus bas) : il n'est plus
  relevé ni compté, son historique reste en base.
- **Rapport mensuel** par client (voir plus bas) : PDF à remettre au client ou à garder,
  montant du mois au prix de vente du client.

Coût estimé, selon la formule publiée par Wasabi : chaque jour,
`max(stockage actif du compte, 1 To) + stockage supprimé encore facturé`, le stockage
actif comptant les objets arrondis et les métadonnées, en To de 1024 Go de 1024³
octets ; l'estimation mensuelle est la moyenne des 30 derniers jours connus × le tarif.
La facture Wasabi fait foi.

Si un réglage ne peut pas être relu (panne passagère, droit retiré à la clé), l'écart
déjà connu reste affiché, évalué sur la dernière valeur lue, et le réglage illisible
devient lui-même une alerte.

Modèle de réglages appliqué par l'audit :

| Réglage | Attendu |
|---|---|
| Versioning | activé |
| Object Lock | activé, rétention par défaut GOVERNANCE 30 jours |
| Anciennes versions | supprimées après 90 jours |
| Marqueurs de suppression orphelins | supprimés |
| Envois multipart interrompus | abandonnés après 7 jours |
| Stratégie du bucket | refuse le HTTP non chiffré et la suppression de versions |

## Installation

Télécharger l'archive de son système depuis les
[releases](https://github.com/E-C-G/kura-ctl/releases), vérifier l'empreinte
avec `SHA256SUMS`, puis lancer `kura-ctl` (`kura-ctl.exe` sous Windows).
La console ouvre le navigateur sur une adresse locale de la forme
`http://kura-<aléa>.localhost:<port>/` (voir *Sécurité*). Si le navigateur ne
résout pas ce nom, relancer avec `--plain-host` pour servir sur `http://127.0.0.1:<port>/`.

| Option | Effet |
|---|---|
| `--data <dossier>` | dossier de la base et du journal (défaut : dossier de configuration de l'utilisateur, `kura-ctl`) |
| `--port <n>` | port local fixe (défaut : un port libre) |
| `--no-browser` | ne pas ouvrir le navigateur (l'adresse est affichée) |
| `--plain-host` | servir sur `127.0.0.1` plutôt que sous un nom aléatoire en `.localhost` |
| `--reset` | effacer la clé d'administration du trousseau (mot de passe maître oublié) |
| `--version` | afficher la version |

Au premier lancement, la console demande :

1. un **mot de passe maître** (12 caractères au moins), redemandé à chaque démarrage ;
2. la **clé d'accès Wasabi de la console** (voir ci-dessous) ; elle est vérifiée
   auprès de Wasabi avant d'être enregistrée ;
3. le **tarif** au To et par mois, pour l'estimation des coûts (modifiable dans Réglages).

## Clé Wasabi de la console

Deux possibilités : une clé **en lecture seule** suffit au lot 1 (observer) ; les écritures
du lot 2 demandent l'utilisateur **`kura-ctl-admin`** (voir plus bas), dont la clé se saisit
dans *Réglages → Clé d'administration*. La console refuse la clé du compte racine.

### Lecture seule

Créer dans la console Wasabi un sous-utilisateur dédié, par exemple `kura-ctl`,
avec un accès programmatique uniquement (pas d'accès à la console web), puis lui
attacher :

1. la stratégie gérée par Wasabi **`WasabiBucketStatsAccess`** (API Stats : espace utilisé par bucket) ;
2. la stratégie suivante, à créer dans *Policies* (stratégie IAM : pas de champ `Principal`) :

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ListerLesBuckets",
      "Effect": "Allow",
      "Action": ["s3:ListAllMyBuckets", "s3:GetBucketLocation"],
      "Resource": "*"
    },
    {
      "Sid": "LireLesReglages",
      "Effect": "Allow",
      "Action": [
        "s3:GetBucketVersioning",
        "s3:GetBucketObjectLockConfiguration",
        "s3:GetLifecycleConfiguration",
        "s3:GetBucketPolicy"
      ],
      "Resource": "arn:aws:s3:::*"
    }
  ]
}
```

Aucune de ces actions ne donne accès au contenu des sauvegardes (pas de
`s3:GetObject`, pas de `s3:ListBucket`). Si une permission manque, la page du
bucket l'indique (« lecture refusée ») au lieu d'afficher un faux écart.

### `kura-ctl-admin` (lot 2)

1. *Policies → Create Policy* : nom `kura-ctl-admin`, contenu ci-dessous (aussi affiché dans
   *Réglages*).
2. *Users → Create User* : `kura-ctl-admin`, accès programmatique seulement ; lui attacher
   cette stratégie et la stratégie gérée `WasabiBucketStatsAccess`.
3. Dans la console : *Réglages → Clé d'administration*, saisir sa clé. Supprimer ensuite la
   clé en lecture seule dans Wasabi.

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "SeConnaitre",
      "Effect": "Allow",
      "Action": [
        "iam:GetUser"
      ],
      "Resource": [
        "*"
      ]
    },
    {
      "Sid": "GererLesUtilisateursDesPostes",
      "Effect": "Allow",
      "Action": [
        "iam:CreateUser",
        "iam:GetUser",
        "iam:PutUserPolicy",
        "iam:GetUserPolicy",
        "iam:ListUserPolicies",
        "iam:ListAttachedUserPolicies",
        "iam:ListGroupsForUser",
        "iam:CreateAccessKey",
        "iam:ListAccessKeys",
        "iam:UpdateAccessKey",
        "iam:DeleteAccessKey",
        "iam:GetAccessKeyLastUsed"
      ],
      "Resource": [
        "arn:aws:iam::*:user/kura-*"
      ]
    },
    {
      "Sid": "PasSurLaConsoleElleMeme",
      "Effect": "Deny",
      "Action": [
        "iam:CreateUser",
        "iam:DeleteUser",
        "iam:UpdateUser",
        "iam:PutUserPolicy",
        "iam:DeleteUserPolicy",
        "iam:AttachUserPolicy",
        "iam:DetachUserPolicy",
        "iam:CreateAccessKey",
        "iam:UpdateAccessKey",
        "iam:DeleteAccessKey",
        "iam:CreateLoginProfile",
        "iam:UpdateLoginProfile",
        "iam:AddUserToGroup"
      ],
      "Resource": [
        "arn:aws:iam::*:user/kura-ctl*"
      ]
    },
    {
      "Sid": "ReglerLesBuckets",
      "Effect": "Allow",
      "Action": [
        "s3:ListAllMyBuckets",
        "s3:CreateBucket",
        "s3:GetBucketLocation",
        "s3:GetBucketVersioning",
        "s3:PutBucketVersioning",
        "s3:GetBucketObjectLockConfiguration",
        "s3:PutBucketObjectLockConfiguration",
        "s3:GetLifecycleConfiguration",
        "s3:PutLifecycleConfiguration",
        "s3:GetBucketPolicy",
        "s3:PutBucketPolicy"
      ],
      "Resource": [
        "*"
      ]
    }
  ]
}
```

- Seulement les droits dont la console se sert : utilisateurs `kura-*` et leurs clés,
  création d'un bucket (avec Object Lock et versioning, lot 4), stratégie, cycle de vie et
  rétention par défaut des buckets. Ni lecture des données (`GetObject`…), ni suppression de
  bucket, ni contournement de rétention.
- **Mise à jour pour le lot 4** : une stratégie `kura-ctl-admin` créée avant la v0.5.0 n'a pas
  `s3:CreateBucket` ni `s3:PutBucketVersioning` ; les ajouter dans Wasabi (*Policies →
  kura-ctl-admin*) pour créer des buckets depuis la console. Sans eux, la création est refusée
  avec ce message, rien d'autre ne change.
- Refus explicite sur `kura-ctl*` : la console ne peut pas modifier son propre utilisateur.
- **Limite à connaître** : qui peut poser la stratégie d'un utilisateur `kura-*` peut créer un
  utilisateur aux droits étendus, et qui peut poser une stratégie de bucket peut s'ouvrir les
  données. Volée, cette clé donne donc un large accès au compte ; seules les versions
  verrouillées en mode conformité (COMPLIANCE) y résistent. Elle ne vit que chiffrée dans le
  trousseau du poste de l'éditeur, derrière le mot de passe maître : disque chiffré et session
  verrouillée sur ce poste.

## Créer un bucket (lot 4)

Page *Buckets*, section *Créer un bucket* : code et nom du client, poste, région, et
éventuellement le nom du bucket (vide : `kura-<client>-<poste>`, en minuscules). La console :

1. crée le bucket **avec Object Lock**, seul moment où il peut être activé (il ne pourra plus
   être retiré), et active le versioning ;
2. le suit tout de suite (import) : si un réglage échoue ensuite, il reste visible avec ses
   écarts et se corrige depuis *Sécuriser le bucket* ;
3. pose les réglages du modèle « sauvegarde standard » : rétention par défaut (GOVERNANCE,
   30 jours), cycle de vie (anciennes versions 90 jours, marqueurs orphelins, envois
   interrompus 7 jours) ;
4. crée l'utilisateur du poste `kura-<bucket>` (sans clé : elle est créée avec le paquet) et sa
   stratégie, puis la stratégie de bucket qui lui refuse la suppression de versions ;
5. relit les réglages chez Wasabi et affiche les écarts au modèle (aucun attendu).

Chaque réglage est réessayé quelques secondes si Wasabi ne voit pas encore le bucket neuf. Un
nom déjà pris (les noms de bucket sont uniques pour tout Wasabi) est refusé sans rien créer.
Tout est noté dans le journal d'audit. Le formulaire ne sert qu'une fois (double clic).

## Sécuriser un bucket existant (lot 2)

Sur la page d'un bucket, section *Sécuriser le bucket* :

| Réglage | Ce qui est écrit |
| --- | --- |
| Stratégie de bucket | refus du HTTP non chiffré, à tous ; refus aux utilisateurs des postes de ce bucket (nommés un par un) de supprimer une version, de contourner ou poser une rétention, de changer le cycle de vie, le versioning, l'Object Lock ou la stratégie, de supprimer le bucket. |
| Cycle de vie | anciennes versions supprimées après 90 jours, marqueurs orphelins nettoyés, envois interrompus abandonnés après 7 jours ; les versions courantes ne sont jamais expirées |
| Rétention par défaut | gouvernance 30 jours, si l'Object Lock est actif (il ne s'active qu'à la création du bucket) |

L'aperçu montre le réglage actuel et le nouveau : chaque écriture **remplace** le réglage
entier (une stratégie qui accordait autre chose est remplacée ; l'ancienne est gardée dans le
journal d'audit). L'aperçu relit le réglage chez Wasabi à l'instant ; si le réglage change
entre l'aperçu et la confirmation, l'écriture est refusée.

La stratégie ne vise jamais la console ni le compte racine : elle nomme les utilisateurs
refusés plutôt que de refuser « à tous sauf la console », ce qui demanderait une clé de
condition sur l'identité (`aws:PrincipalArn`) que Wasabi ne documente pas ; une clé absente
rendrait le refus applicable à tous. Au pire, elle ne protège pas ; elle ne peut pas enfermer
la console hors du bucket. Tant qu'aucune clé de poste n'a été créée par la console, seule la
règle HTTPS est posée ; après la création de la clé du poste, la page du bucket signale
l'écart et propose de réappliquer la stratégie. Exemple de stratégie générée :

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "HTTPSObligatoire",
      "Effect": "Deny",
      "Principal": {
        "AWS": "*"
      },
      "Action": [
        "s3:*"
      ],
      "Resource": [
        "arn:aws:s3:::acme-srv01",
        "arn:aws:s3:::acme-srv01/*"
      ],
      "Condition": {
        "Bool": {
          "aws:SecureTransport": "false"
        }
      }
    },
    {
      "Sid": "PostesSansSuppression",
      "Effect": "Deny",
      "Principal": {
        "AWS": [
          "arn:aws:iam::100000000042:user/kura-acme-srv01"
        ]
      },
      "Action": [
        "s3:DeleteObjectVersion",
        "s3:BypassGovernanceRetention",
        "s3:PutObjectRetention",
        "s3:PutLifecycleConfiguration",
        "s3:PutBucketVersioning",
        "s3:PutBucketObjectLockConfiguration",
        "s3:PutBucketPolicy",
        "s3:DeleteBucketPolicy",
        "s3:DeleteBucket"
      ],
      "Resource": [
        "arn:aws:s3:::acme-srv01",
        "arn:aws:s3:::acme-srv01/*"
      ]
    }
  ]
}
```

## Clé d'un poste et paquet `.kura` (lot 2)

*Créer une clé et un paquet* crée si besoin l'utilisateur `kura-<bucket>` (un utilisateur par
bucket : deux postes ne reçoivent jamais le même ; un utilisateur `kura-*` existant n'est repris
que s'il n'a pas d'autre droit que l'accès à ce bucket) avec la stratégie ci-dessous (son seul bucket, sans droit de supprimer une version), puis une clé
d'accès, remise dans un paquet `.kura` chiffré (AES-256-GCM, PBKDF2-SHA256) :

- le **mot de passe** du paquet s'affiche une seule fois, à transmettre par un autre chemin
  que le fichier ;
- le **fichier** se télécharge une seule fois, dans les 30 minutes, et s'ouvre sur le poste
  pendant 72 heures ; la console ne garde pas le secret ;
- sur le poste, `kura-agent import fichier.kura` (kura-agent 0.5 ou plus récent, console
  d'administration) essaie la clé auprès de Wasabi avant de remplacer l'ancienne ;
- la case « ajouter une nouvelle clé de signature des certificats de PRA », cochée par défaut,
  ajoute au paquet « clé seule » une clé de signature (voir [Certificats de PRA](#certificats-de-pra-evo-22)) ;
  un kura-agent antérieur à 0.27 refuse alors le paquet : décocher pour un tel poste ;
- une fois la sauvegarde suivante réussie, *Confirmer l'installation* (nom du bucket à
  retaper) : la console vérifie auprès de Wasabi que la nouvelle clé a déjà servi ; Wasabi
  mettant cette date à jour avec retard, la case « vérifié sur le poste » (une sauvegarde
  réussie constatée sur le poste) en tient lieu, et le journal note laquelle des deux preuves a
  servi ; sans aucune, rien n'est désactivé. Puis la console désactive les clés qu'elle avait créées **avant** elle pour ce poste,
  jamais une plus récente ; une clé désactivée reste réactivable,
  et devient supprimable après 7 jours. Une ancienne clé créée à la main dans Wasabi se
  désactive dans la console Wasabi (la console n'a de droits que sur les utilisateurs `kura-*`).
- la colonne *Dernière utilisation* affiche la date que donne Wasabi, ou « inconnue » quand il
  n'en donne pas (date pas encore mise à jour, lecture impossible, clé inactive) : l'absence de
  date ne prouve pas que la clé n'a jamais servi.

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ListerSonBucket",
      "Effect": "Allow",
      "Action": [
        "s3:ListBucket",
        "s3:ListBucketVersions",
        "s3:GetBucketLocation"
      ],
      "Resource": [
        "arn:aws:s3:::acme-srv01"
      ]
    },
    {
      "Sid": "LireEcrireSonBucket",
      "Effect": "Allow",
      "Action": [
        "s3:GetObject",
        "s3:GetObjectVersion",
        "s3:PutObject",
        "s3:DeleteObject",
        "s3:AbortMultipartUpload",
        "s3:ListMultipartUploadParts"
      ],
      "Resource": [
        "arn:aws:s3:::acme-srv01/*"
      ]
    }
  ]
}
```

La vue d'ensemble signale une clé remise depuis plus de 3 jours sans confirmation, et une
clé de plus de 90 jours (rotation due), avec un lien vers les clés du poste : la rotation se
fait par un paquet « clé seule » (`kura-agent import`), puis la confirmation désactive l'ancienne.

**Limite du mode gouvernance.** La console peut modifier les stratégies : compromise, elle
pourrait finir par s'ouvrir le droit de supprimer des versions verrouillées en gouvernance.
Seul le mode conformité (aucun contournement possible, compte racine compris) protège aussi
contre la console elle-même, au prix de ne jamais pouvoir effacer avant échéance.

## Installer un poste en une fois (lot 3)

**Configuration du poste.** Sur la page du bucket, *Préparer la configuration du poste* ouvre le
`config.yaml` de kura-agent pour ce poste, prérempli à partir du bucket (bucket, endpoint,
région, `aws_credentials: credential:wasabi`, une sauvegarde quotidienne à adapter). Le
**système du poste** se choisit dans le même formulaire : Windows (64 bits), Ubuntu 24.04 /
Debian 12 (amd64) ou Ubuntu 24.04 / Debian 12 (arm64) ; un lien par système recharge le modèle de départ adapté
(sources `D:/…` ou `/home/…`). *Vérifier et enregistrer* le contrôle avec le code même de
l'agent (`pkg/config`), plus les règles de la console :

- `profile.bucket`, `endpoint` et `region` sont ceux du bucket ;
- la clé du poste passe par `profile.aws_credentials: credential:<nom>` ;
- **aucun secret en clair** (la base de la console n'est pas chiffrée) : URL de ping et jeton
  du bilan en `credential:<nom>`, l'ancienne forme `notify.webhook` est refusée ;
- `profile.aws_cli` vide (ou l'emplacement du MSI, `/usr/local/bin/aws` sous Linux) : la CLI
  AWS est installée par l'agent ; sous Linux, la CLI en snap est refusée (inutilisable par le
  service) ;
- sources en chemins complets du système du poste (`D:/Donnees`, `${PROFILE:alice}/Documents`,
  `\\nas\partage` ; `/home/alice/Documents` sous Linux, où `${PROFILE:alice}` vaut `/home/alice`) ;
- sous Linux, ni `pre_tasks`, ni `post_tasks`, ni `tray` (pas d'icône) ;
- test de restauration (`verify`, ci-dessous) : URL de ping et jeton de `verify.report` en
  `credential:<nom>`, comme ceux de `notify.report` ;
- préparations (`tools`, `prepare`, `encryption`, voir ci-dessous) : outils et sources en chemins
  complets du système du poste ;
- `locked_files` : fichiers qu'un logiciel garde ouverts (base de gestion en TSE, classeur
  ouvert), tolérés sans mettre le job en échec et suivis jusqu'à leur envoi, avec avertissement
  s'ils n'ont aucune copie ou après `remind_after` ; `tolerate: ["*"]` refusé (exemple commenté
  dans le modèle Windows). Avertissement à l'enregistrement : la tolérance ne sauvegarde pas un
  fichier resté ouvert, prévoir la fermeture du logiciel et vérifier une restauration ;
- fréquence et filtre propres à un job (`every`, `days`, `include`, kura-agent 0.27) : vérifiés
  par le code de l'agent, en exemple commenté dans le modèle ;
- l'existence des sources, des comptes et des outils, leurs droits et les clés gpg ne sont
  vérifiés que sur le poste (`kura-agent install`, `validate`).

**Préparations.** Archives zip, exports de bases (PostgreSQL, MySQL/MariaDB, SQL Server), volumes
Docker et chiffrement gpg ou age s'écrivent dans le `config.yaml` (format et exemples dans le README de
kura-agent ; un exemple commenté figure dans le modèle de départ). La console les vérifie avec
le code de l'agent, puis selon le système du poste :

- outils (`tools`) et sources en chemins complets du système, jamais sur un partage réseau ni en
  snap ; sous Windows, `tools.zip` est 7-Zip (Info-ZIP n'y est plus maintenu) ;
- `engine: sqlserver` sous Windows seulement ; pas de `socket` sous Windows ;
- `docker_volume` sous Linux seulement (Docker Engine en root) ; avertissement à
  l'enregistrement : avec le gel (`pause: true`, défaut), le service rejoint le groupe `docker`,
  l'équivalent des droits root sur la machine ; avec `pause: false`, la copie n'est pas figée ;
- un job envoie `${STAGING:<id>}`, jamais le clair d'une préparation chiffrée ;
- mot de passe d'une base en `credential:<nom>` seulement : il est demandé, comme l'URL de ping,
  à la création du paquet, et n'est jamais conservé par la console ;
- clés publiques seulement : clé privée gpg ou identité age (`AGE-SECRET-KEY-…`) refusées.

La page du poste montre ensuite, pour chaque export de base, les commandes qui créent le rôle
dédié en lecture seule sur le serveur (PostgreSQL `pg_read_all_data`, MySQL/MariaDB `SELECT,
SHOW VIEW, TRIGGER, EVENT, LOCK TABLES, PROCESS`, SQL Server `db_backupoperator` dans chaque base,
`CREATE ANY DATABASE` avec `verify`), sans mot de passe ; et, pour chaque chiffrement, les
destinataires (empreintes gpg groupées comme dans Kleopatra, clés age) que chaque fichier aura ;
pour chaque préparation `docker_volume`, ses volumes, l'arrêt attendu (conteneurs gelés au plus
`max_pause`, ou aucun) et les commandes de rechargement d'un volume (restauration de l'archive,
volume recréé, `tar --numeric-owner`). Le socket Docker se joint sans secret : rien de plus à
saisir à la création du paquet.

**Test de restauration.** Le modèle de départ porte la section `verify` de kura-agent (0.26) :
après une sauvegarde planifiée réussie, le poste relit tous les 7 jours (`every`, de `1d` à `90d`,
ou `off` pour la commande manuelle seule) un échantillon depuis le bucket, 20 fichiers par job
plus le plus récent (`sample_files`) et 5 GB au plus (`max_bytes`), et le contrôle : tailles,
sommes, source, résultats des préparations (format et contrôles dans le README de kura-agent).
Rien n'est écrit dans le bucket, la clé du poste suffit. La page du poste dit si le test est
planifié, tous les combien, ce qu'il relit et par quel bilan : un check healthchecks dédié
(`verify.report`, période réglée sur `every`) est conseillé, son URL de ping se saisit à la
création du paquet ; sans lui, le test ne fait qu'un signal sur le check de la sauvegarde, qui
n'alerte pas s'il cesse. Un job chiffré n'est contrôlé qu'en structure (avertissement à
l'enregistrement) : ni le poste ni la console ne détiennent la clé privée. Avec
`sample_files: 0`, un job de fichiers ne relit aucun fichier et son test finit partiel, jamais
« réussi » (kura-agent 0.28) : avertissement à l'enregistrement. La console lit la
fréquence de chaque poste (`poste.VerifyOf`) et le résultat des tests par les certificats de PRA
importés (voir [Certificats de PRA](#certificats-de-pra-evo-22)) ; le rapport mensuel les reprend
(EVO-13, lot 3). Avec
`verify.certificate: true` (kura-agent 0.27, actif dans le modèle de départ), chaque test
planifié réussi ou partiel produit un certificat de PRA signé par la clé du poste.

**Clés du chiffrement.** Le client fournit ses clés publiques et garde seul les clés privées :
ni le poste, ni la console, ni l'éditeur n'en détiennent, et l'éditeur ne peut pas déchiffrer
les sauvegardes chiffrées. La copie hors ligne (ou une seconde clé déclarée) est à la charge du
client : perdre toutes ses clés privées rend les sauvegardes illisibles, sans recours. La console
n'enregistre que les clés publiques, dans la configuration du poste.

Le texte est conservé tel que saisi (commentaires compris), revérifié à chaque affichage et à
chaque création de paquet.

**Paquet d'installation complète.** *Créer une clé et le kit d'installation* demande les
valeurs des autres secrets de la configuration (URL de ping…, jamais conservées par la
console), tout est vérifié **avant** de créer la clé chez Wasabi, puis le paquet `.kura`
(type `installation`) réunit la configuration, la clé du poste et ces secrets, chiffrés comme
le paquet « clé seule ». Mot de passe affiché une fois, téléchargement unique dans les
30 minutes, ouvrable 72 heures.

**Kit zip.** Le paquet se télécharge seul ou dans un kit `kura-<bucket>-<date>.zip` (l'un ou
l'autre, une seule fois), préparé pour le système du poste au moment de la création du paquet :

| Système | Fichier | Origine |
|---|---|---|
| Windows | `kura-agent.exe`, `kura-agentw.exe` | dernière release de kura-agent de la série de la console, zip vérifié avec son `SHA256SUMS` |
| Windows | `AWSCLIV2.msi` | `https://awscli.amazonaws.com/AWSCLIV2.msi` |
| Linux | `kura-agent_<version>_<arch>.deb` | dernière release de kura-agent de la série de la console, vérifié avec son `SHA256SUMS` |
| Linux | `awscli-exe-linux-<x86_64\|aarch64>.zip` et `.sig` | `https://awscli.amazonaws.com/`, la signature PGP avec le zip |
| tous | `<bucket>-<date>.kura` | le paquet chiffré |
| tous | `LISEZMOI.txt` | contenu, sommes SHA-256, étapes sur le poste |

**Version de kura-agent livrée.** La console vérifie les configurations avec le code d'une série
de kura-agent (0.28, celle de son `go.mod`) : le kit livre la dernière version publiée de cette
série, correctifs compris, jamais une série plus récente, qui pourrait refuser une configuration
acceptée ici. Quand une série plus récente existe, le `LISEZMOI.txt` le signale : mettre à jour
kura-ctl pour la livrer. Le poste passe ensuite aux versions suivantes par `self-update`. Un
certificat de PRA produit par un poste ainsi passé à une série plus récente que la console est
signalé (voir [Certificats de PRA](#certificats-de-pra-evo-22)) : la console en ignore les
champs ajoutés depuis.

Les composants sont gardés en cache dans `<données>/kit` ; la CLI AWS est retéléchargée au-delà
de 30 jours. Si GitHub ou AWS est injoignable, le kit échoue sans consommer le paquet, qui
reste téléchargeable seul (le poste téléchargera alors la CLI AWS) ; une CLI AWS déjà en cache
sert encore. La signature de la CLI AWS (Authenticode Amazon du MSI, PGP « AWS CLI Team » du
zip Linux) est vérifiée par kura-agent sur le poste, avant installation.

**Limite.** Les exécutables de kura-agent sont vérifiés contre le `SHA256SUMS` de la même release :
cela protège d'un fichier corrompu, pas d'une release publiée par quelqu'un qui aurait pris la
main sur le dépôt. Les adresses de téléchargement sont limitées aux releases de
`E-C-G/kura-agent` ; signer les releases (clé publique intégrée à la console) fermerait ce point.

Sur un poste Windows, kit décompressé, dans une console d'administration :

```bat
kura-agent.exe install --package acme-srv01-20261026.kura
```

Sur un poste Ubuntu 24.04 ou Debian 12, kit décompressé, dans un terminal ouvert dans son dossier :

```sh
sudo apt install ./kura-agent_0.7.0_amd64.deb
sudo kura-agent install --package acme-portable01-20261026.kura
sudo systemctl start --no-block kura-sync.service   # première sauvegarde
```

Debian 12 (systemd 252) demande kura-agent 0.23 ou plus récent : le paquet des versions
précédentes exige systemd 254 et `apt` le refuse. Sans `ImportCredential=` (systemd 254),
l'agent déclare lui-même chaque secret du coffre au service (`LoadCredentialEncrypted=`, voir
le README de kura-agent) ; le paquet `.kura` et la configuration sont les mêmes que sous Ubuntu.

`install` demande le mot de passe, installe la CLI AWS si elle manque, range les secrets dans
le coffre, vérifie l'accès au bucket, crée la tâche planifiée et l'icône (Windows) ou le
compte `kura-agent` et le minuteur `kura-sync.timer` (Linux), puis supprime le paquet. Une
fois la première sauvegarde réussie, *Confirmer l'installation* sur la page du bucket.

## Configuration modifiée sur le poste (lot 6)

Sur un poste installé, la configuration peut changer sans passer par la console :
`kura-agent config apply` ou *Modifier la configuration…* de l'icône (kura-agent 0.20). La
console garde alors une version périmée, qu'un nouveau paquet d'installation réinstallerait.
Elle suit donc l'empreinte de la configuration connue sur le poste (aux fins de ligne près),
notée quand un paquet d'installation complète est créé, quand la configuration du poste est
importée, ou quand elle est déclarée appliquée.

**Importer.** Page du poste, *Importer la configuration du poste* :

1. relever le texte sur le poste : icône Kura → *Afficher la configuration* (Bloc-notes),
   Ctrl+A, Ctrl+C ; ou `type C:\ProgramData\Kura\config.yaml` en console d'administration ;
   `sudo cat /etc/kura/config.yaml` sous Linux ;
2. le coller : il est vérifié comme une configuration saisie dans la console (même bucket,
   système du poste, aucun secret en clair : la configuration ne référence ses secrets que par
   `credential:<nom>`, aucun ne quitte le poste) ;
3. l'aperçu montre les différences avec la version de la console ; retaper le nom du bucket
   pour importer. Si la version de la console change entre l'aperçu et la confirmation,
   l'import est refusé. La version remplacée de la console est gardée dans le journal d'audit.

Rien n'est écrit chez Wasabi ni sur le poste.

**Renvoyer une modification vers le poste.** Après une modification dans la console, la page du
poste la signale « à appliquer » (et la page du bucket « à appliquer sur le poste ») et donne :

- le `config.yaml` à télécharger ;
- la commande à lancer sur le poste, dans son dossier (console d'administration, ou `sudo` sous
  Linux) : `kura-agent config apply config.yaml --expect-sha256 <empreinte du poste>`. Si la
  configuration a encore changé sur le poste depuis, `config apply` refuse et n'écrase rien :
  l'importer à nouveau. L'empreinte aux fins de ligne près demande kura-agent 0.21 ou plus
  récent (le kit livre la série 0.27) ; une 0.20
  refuse (« configuration modifiée ») : appliquer sans `--expect-sha256` après avoir comparé, ou
  par l'éditeur de l'icône ;
- *Appliquée sur le poste* (nom du bucket à retaper) pour le noter ; ou réimporter la
  configuration du poste, ce qui le vérifie.

Une configuration préparée avant cette version a une version du poste « inconnue » : l'importer
une fois depuis le poste.

## Bucket supprimé chez Wasabi

La console ne supprime jamais de bucket. Un bucket supprimé chez Wasabi (depuis sa console)
reste suivi par kura-ctl : chaque actualisation le trouve « introuvable » et l'alerte revient.
La page du bucket le signale quand le dernier relevé ou la dernière collecte ne l'ont pas
trouvé, et propose *Retirer du suivi* (`/buckets/<nom>/retirer`) :

1. la console relit à l'instant la liste des buckets du compte : si le bucket y est encore,
   ou si la liste est illisible, rien n'est retiré ;
2. elle relit les clés créées pour son poste : tant que l'une est encore active chez Wasabi,
   rien n'est retiré. Les désactiver d'abord (*Clés du poste*, sur la même page) : après le
   retrait, la page du bucket n'existe plus ;
3. le nom du bucket est retapé pour confirmer ; le retrait est noté au journal d'audit.

Le bucket quitte alors la vue d'ensemble, les alertes (clés comprises) et les actualisations ;
la page *Buckets* le liste parmi les « Retirés du suivi », avec la date. Sa ligne reste en base,
avec l'usage collecté, les clés et la configuration du poste (migration 7 : colonne
`removed_at`). L'utilisateur `kura-<bucket>` reste chez Wasabi (ses clés désactivées) : le
supprimer dans la console Wasabi s'il ne sert plus, kura-ctl ne supprime pas d'utilisateur. Le
poste qui sauvegardait dans ce bucket finit chaque exécution en erreur : le désinstaller
(`kura-agent uninstall`) ou le diriger vers un autre bucket.

Limites : le coût estimé ne compte plus ce bucket, alors que Wasabi facture encore ses données
supprimées depuis moins de 90 jours (la facture Wasabi fait foi) ; un bucket recréé plus tard
sous le même nom ne peut pas être importé (son usage se mêlerait à l'historique de l'ancien) ;
un retrait ne s'annule pas depuis la console.

## Fiche de restauration (EVO-07)

Pour qu'un technicien qui n'a jamais vu le poste puisse restaurer ses données, la page du
bucket propose une **fiche de restauration** : où sont les sauvegardes, comment elles sont
rangées, quelles commandes lancer et dans quel ordre, ce qu'il faut avoir sous la main. Elle
s'imprime depuis le navigateur (bouton *Imprimer* de la page) ou se télécharge en **PDF** (A4,
pour le classeur) ou en **Markdown** (pour la documentation du client), en **français** ou en
**anglais** (mêmes commandes). À ranger hors du poste. La vue d'ensemble propose, par client,
**toutes les fiches** en un seul PDF : une page de garde (postes, empreintes, postes sans fiche
et pourquoi), puis une fiche par poste.

**PDF.** Écrit par la console elle-même (`internal/pdf`), sans bibliothèque ajoutée : polices
standard des lecteurs PDF (Helvetica, Courier), rien d'embarqué, texte en codage WinAnsi
(français et anglais ; une flèche devient `->`). Même contenu que la page et le Markdown ; une
commande trop longue continue à la ligne suivante, en retrait, sans rien perdre. Chaque page
porte le titre, l'empreinte courte et son numéro.

**Contenu**, dans l'ordre d'une intervention : en-tête (client, poste, système, date, empreinte
de ce qui est décrit), avant de commencer (ce qu'il faut en plus de la fiche, que faire si la
console elle-même est perdue), où sont les sauvegardes (région, point d'accès, bucket, compte
Wasabi s'il est connu), ce qui est gardé et combien de temps (versioning, rétention des
anciennes versions, Object Lock au dernier relevé), plan du bucket (un job par ligne : dossier,
préfixe, exclusions, fréquence), préparations et fichiers qu'elles déposent, ce qu'il faut avoir
(clés du poste, clés publiques du chiffrement, détenteurs des clés privées), procédures,
remarques, contacts, dernier test (« aucun test enregistré » tant que le certificat de PRA
n'existe pas).

**Procédures**, avec les vrais chemins, préfixes et bucket du poste, et les commandes de son
système (Windows : `"C:\Program Files\Kura\kura-agent.exe"` en console d'administration ;
Linux : `sudo kura-agent`) : retrouver un fichier ou un dossier (`restore --versions`, `--list --at`,
`--to`), revenir à l'état d'une date après un rançongiciel (`restore --all --at … --to`, jamais
`--in-place` sur un poste non nettoyé), poste perdu ou remplacé (`config.yaml` et paquet « clé
seule » de la console, `kura-agent import --config … --no-test`, `restore --all --config …`, droits
avec `icacls` ou `chown`, sauvegarde réinstallée seulement ensuite), et seulement si la
configuration en a : remonter une base exportée (`pg_restore`, `mysql`, `RESTORE DATABASE`),
recharger un volume Docker, déchiffrer un fichier (`age -d`, `gpg -d`). Chaque commande
`kura-agent` de la fiche est rejouée par les tests contre l'analyseur d'options de la série de
kura-agent importée par la console.

**Consigne de garde des clés privées.** Pour un poste qui chiffre avec age ou gpg, une consigne
à remettre au client : clés publiques de la configuration, recommandations (deux copies sur deux
supports en deux lieux, jamais sur le poste ni dans le bucket ni chez l'éditeur, deux détenteurs
nommés, contrôle annuel, perte d'une clé, départ d'un détenteur), accusé de réception à signer.
Avec elle, un **fichier témoin** par clé age (`kura-temoin.age`), chiffré par la console avec la
bibliothèque age de kura-agent pour cette seule clé publique ; il ne contient qu'une phrase fixe.
S'il s'ouvre (`age -d -i identite.txt kura-temoin.age`), la copie de la clé privée est bonne.
Pour une clé gpg, le contrôle est une signature (`gpg --clearsign --local-user <empreinte>`).

**Champs complémentaires**, sur la page du bucket (nom du bucket à retaper, ligne d'audit avec
les champs changés) : contact chez le client, détenteurs des clés privées et où ils disent les
garder, remarques de restauration. Le contact de l'éditeur se règle dans *Réglages*. Un texte
qui ressemble à un secret (clé Wasabi, `AGE-SECRET-KEY-`, bloc de clé privée, mot de passe,
mot de passe de paquet, URL de ping) est refusé.

**Sécurité.** La fiche sera imprimée, rangée, parfois perdue : elle aide à restaurer sans donner
à elle seule l'accès aux données. Elle contient le bucket, la région, les identifiants d'accès des
clés du poste, les clés publiques, les noms des références `credential:<nom>`, les dossiers et
préfixes ; jamais une clé secrète, un mot de passe de paquet, une clé privée, la valeur d'un
secret du coffre ni l'URL de ping. Restaurer demande toujours, en plus, une clé du poste et, pour
les données chiffrées, la clé privée du client. Les tests cherchent dans le HTML, le PDF et le
Markdown générés les secrets connus de la console et du paquet.

**Sans lecture du bucket.** La fiche se fait hors ligne, à partir de la configuration du poste en
base (décodée par `pkg/config` de kura-agent), des réglages du bucket au dernier relevé et des
clés du poste : rien n'est lu ni écrit chez Wasabi ni sur le poste, aucune nouvelle action dans
les stratégies. Elle décrit ce qui est **prévu**, pas ce qui est réellement dans le bucket.

**Fiche refusée ou à vérifier.** Un poste sans configuration dans la console (installé avant le
lot 6) n'a pas de fiche : le bouton devient *Importer d'abord la configuration du poste*. Si la
configuration connue sur le poste diffère de celle de la console, ou est inconnue, la fiche porte
un bandeau : importer la configuration avant d'imprimer. Même chose pour des réglages jamais
relevés.

**Journal.** Chaque affichage, impression et téléchargement (PDF, Markdown, recueil du client,
fichier témoin) note au journal d'audit la langue et l'empreinte de la configuration, des
réglages, des clés et des champs décrits ; la même empreinte est imprimée dans l'en-tête et en
entier en pied de page.

**À réimprimer.** L'impression (bouton *Imprimer*) et les téléchargements PDF et Markdown notent
aussi la fiche comme **remise**, avec son empreinte. Si la configuration du poste, les réglages
du bucket, les clés du poste ou les champs changent ensuite, la page du bucket affiche « Fiche
de restauration à réimprimer » et la vue d'ensemble le signale (alerte moyenne, et compte par
client). La consigne a sa propre empreinte : clés publiques age et gpg de la configuration,
détenteurs et lieux des copies ; un nouveau destinataire la fait passer « à remettre au client »,
un job ajouté non. Une fiche jamais remise n'est pas une alerte (« jamais imprimée » sur la page
du bucket). Le bouton *Imprimer* envoie l'empreinte de la page : si elle a changé depuis son
affichage, l'impression n'est pas notée et la page demande d'être rechargée. Imprimer avec
Ctrl+P sans le bouton n'est pas noté.

**Limites.** Postes Windows et Linux, les deux systèmes que la console sait préparer (macOS
viendra avec les postes macOS). Le lien vers le dernier certificat de PRA attend EVO-22 : la
fiche dit « aucun test enregistré ».

## État des postes (EVO-05)

La console montre, pour chaque poste, si sa **dernière sauvegarde** a réussi et quand, sans
ouvrir healthchecks.io à côté. kura-agent ne change pas : il continue d'envoyer `/start`, le
succès ou `/fail` avec le bilan, et `/log`. La console **lit** l'état des checks avec une clé
API **en lecture seule** du projet healthchecks ; elle n'envoie aucun ping et ne modifie aucun
check. Un seul projet healthchecks (une seule clé) pour toute la console.

**Régler la clé** (*Réglages › healthchecks*) : dans healthchecks, projet › *Settings* ›
*API Access* › *Create read-only API key*, puis la saisir avec le mot de passe maître.
L'adresse de l'API est `https://healthchecks.io` par défaut ; une instance auto-hébergée se
règle par son adresse, en HTTPS seulement, sur une adresse publique : une adresse qui se résout
en adresse interne (bouclage, réseau privé, lien local) est refusée, et aucune redirection n'est
suivie (la clé ne part jamais ailleurs). Derrière un mandataire (`HTTPS_PROXY`), c'est lui qui
joint l'API. À l'enregistrement, la console lit la liste des
checks : si la réponse contient l'UUID (`uuid`) ou l'URL de ping (`ping_url`) d'un check, la
clé est en lecture et écriture et elle est **refusée** (« créer une clé en lecture seule… ») :
avec elle, la console pourrait envoyer un faux succès. Le même contrôle a lieu à chaque
relevé : une telle réponse arrête les relevés jusqu'à une nouvelle clé. La clé est chiffrée
**avec la clé d'administration Wasabi**, dans le trousseau, derrière le mot de passe maître :
elle n'est jamais dans la base, le journal d'audit, les journaux, un paquet `.kura`, une fiche
ou un rapport. *Retirer la clé* (même section) fait passer tous les postes « non suivis » ; les
liens restent pour une prochaine clé du même projet. Changer le mot de passe maître ou la clé
d'administration garde la clé healthchecks.

**Lien poste–check.** La console ne connaît pas l'URL de ping d'un poste (elle n'est que dans
le paquet `.kura`, sous `credential:hc-url`) et la clé en lecture seule ne donne pas l'UUID du
check : le lien se fait par le **`unique_key`** du check, noté une fois par poste.

- **Automatique** : au relevé, un poste sans lien est lié au check dont le slug ou le nom est
  égal au nom du bucket, s'il est le seul et qu'il n'est lié à aucun autre poste. Convention
  pour les nouveaux postes : slug du check = nom du bucket, tags `kura <code client>`.
- **Manuel** : la section *Dernière sauvegarde* de la page du poste liste les checks du projet
  qui ne sont liés à aucun autre poste (celui au nom du bucket en tête) ; *Lier* enregistre le
  lien et relève l'état tout de suite.
- **Contrôle** : un check ne peut être lié qu'à un seul poste. Un check lié qui disparaît de
  l'API fait passer le poste en « check introuvable ». *Délier ce check* le fait passer
  « non suivi » ; il n'est alors plus lié automatiquement.
- Un poste sans check lié, ou dont la configuration envoie le bilan par webhook
  (`notify.report.type: webhook`), affiche « non suivi », jamais « OK ».

Chaque réglage de clé, retrait, lien et déliaison laisse une ligne au journal d'audit (sans la
clé).

**Relevés.** Tant que la console est déverrouillée : `GET /api/v3/checks/` au déverrouillage,
puis toutes les 10 minutes (un appel par relevé, quel que soit le nombre de postes, loin de la
limite d'environ 100 appels par minute). Console fermée ou verrouillée, rien n'est relevé : la
clé n'est déchiffrée qu'à l'ouverture. En cas d'erreur (réseau, 401, 429), la console garde le
dernier état connu, avec sa date ; au-delà d'une heure sans relevé réussi, un bandeau le
signale.

**Affichage.**

- **Vue d'ensemble** : colonne *Dernière sauvegarde* : OK, En retard (délai de grâce), Échec
  ou absente (`down` : échec envoyé par `/fail`, ou rien reçu à temps), En pause, Nouveau
  (aucun signal depuis la création du check), Non suivi, Check introuvable, avec la date du
  dernier signal ; « sauvegarde en cours » après un `/start`. Les postes en défaut (échec,
  introuvable, en retard) sont en tête, et leur nombre s'affiche en haut de la page.
- **Page du poste** : état, check lié et comment, dernier signal, prochain attendu, période et
  délai de grâce, date du relevé ; lien vers healthchecks pour lire le bilan détaillé, que la
  console ne lit jamais (il demande une clé en lecture et écriture).

Un `/start` n'avance pas le « dernier signal » chez healthchecks (seuls le succès et `/fail`
le font ; vérifié dans le code de healthchecks, `Check.ping`) : il ne passe pas un poste en OK.

**Historique (lot 2).**

- **Changements d'état** : une fois par heure (et tout de suite après un lien),
  `GET /api/v3/checks/<unique_key>/flips/` pour chaque check lié ; les passages à « échec » et
  les retours à OK sont gardés dans la console **sans limite**, alors que healthchecks n'en
  garde que trois mois. La page du poste liste les 20 derniers, avec la durée de l'état
  précédent.
- **Jours relevés** (`hc_days`, jours de Paris) : à chaque relevé, le jour est noté relevé,
  avec l'état en fin de jour ; il compte **un succès** quand le dernier signal avance ce
  jour-là et que le check est OK. Un `/start` seul n'avance pas le dernier signal ; un `/fail`
  l'avance mais passe le check en échec : ni l'un ni l'autre ne compte un succès. Un jour où
  la console est restée fermée n'a pas de ligne : il est « non relevé », jamais « échec ». Le
  rapport mensuel (EVO-13, lot 2) lit ces jours (`Store.HCSuccessDays`).
- **Bande des 90 jours** sur la page du poste, un carré par jour : succès, échec (passage à
  échec ce jour-là, ou échec en fin de jour), rien reçu, non relevé (console fermée), avant le
  suivi ; avec le nombre de jours réussis.
- **Page du client** : nombre de postes OK, en retard, en échec, et non suivis.

Les jours de succès ne se rattrapent pas : seuls les changements d'état comblent les trous
d'une console fermée. Une console qui tournerait en continu sur un serveur n'aurait plus de
jours « non relevé », sans autre changement.

## Rapport mensuel par client (EVO-13)

Un **PDF par client et par mois calendaire** (du 1er au dernier jour, heure de Paris), qui
résume le mois écoulé pour **facturer** (volume moyen du mois et montant au prix de vente du
client) et pour **montrer la valeur du service** au client. Page **Rapports** de la console :
choix du client, du mois (par défaut le mois précédent), de la langue (français ou anglais) et
de la version, bouton *Aperçu* (le rapport en HTML), puis *Produire le PDF*. La page du client
(`/clients/<code>`, liens depuis la vue d'ensemble et la page Rapports) règle son prix de vente,
produit ses rapports et liste ceux déjà produits.

**Version client**, à remettre : en-tête de l'entreprise, client, mois, date d'émission, numéro
(`ACME-2026-11`) ; synthèse en trois lignes (volume en fin de mois, évolution, état général :
« tout est en ordre » ou les points à voir) ; espace sauvegardé par bucket (début et fin du mois,
moyenne, objets, courbe jour par jour dessinée en traits) ; activité (envoyé, téléchargé) ;
protection (versioning, Object Lock et rétention, conformité au modèle, dernière fiche de
restauration remise) ; sauvegardes réussies par poste ; dernier test de restauration par poste ;
montant du mois si un prix est réglé.

**Sauvegardes réussies** (lot 2, d'après l'état des postes d'EVO-05) : pour chaque poste lié à
un check healthchecks, le nombre de jours du mois avec au moins une sauvegarde réussie sur le
nombre de jours relevés, la dernière réussite, le plus long trou (jours relevés consécutifs sans
réussite) et les jours non relevés. La console ne relève l'état que lorsqu'elle est ouverte et
déverrouillée : un jour non relevé ne compte ni en réussite ni en échec. Un poste qui n'est lié à
aucun check affiche « non suivi par la console » ; un poste avec des jours sans réussite est un
point à voir dans la synthèse.

**Dernier test de restauration** (lot 3, d'après les certificats de PRA importés, voir
[Certificats de PRA](#certificats-de-pra-evo-22)) : pour chaque poste, le dernier test certifié
avant la fin du mois (date, résultat réussi ou partiel, numéro du certificat, durée du test),
le nombre de tests certifiés pendant le mois, et une ligne « durée mesurée sur un échantillon de
X ; restauration complète estimée à Y au même débit (estimation) », plus « contenu d'aucun
fichier contrôlé pour <jobs> » quand le dernier test en porte la réserve. Points à voir dans la
synthèse : dernier test partiel ; dernier test **trop ancien** à la fin du mois (plus que la
fréquence du test du poste plus 7 jours, ou 90 jours sans test planifié, le seuil des alertes de
la vue d'ensemble) ; **aucun test certifié** alors que le poste a une clé de signature en service
depuis plus que ce seuil. Un certificat signé par une clé révoquée n'a plus de valeur : il est
écarté (compté en version interne). Un poste sans clé de signature ni certificat affiche « non
suivi par la console ». Le seuil suit la configuration du poste enregistrée aujourd'hui, pas
celle du mois couvert ; un certificat importé après coup pour un test du mois change le rapport
(« version 2 » s'il est produit à nouveau).

**Version interne**, qui ne sort pas de chez vous (mention « Document interne, ne pas
transmettre au client » en haut de chaque page) : la même chose, plus le coût Wasabi estimé du
client (avec sa part du minimum d'1 To quand le compte est sous ce seuil), la marge, le
supprimé encore facturé, les clés des postes (identifiants tronqués, dernière utilisation
connue, clés à révoquer), les notes de poste, l'empreinte du dernier certificat de PRA et les
certificats écartés (clé révoquée), et l'avertissement « console en retard sur l'agent » quand
le dernier certificat vient d'une série de kura-agent plus récente que la console. Sans prix de vente, elle signale « prix de
vente non réglé ».

**Calculs.**

- Volumes : stockage actif comme Wasabi le facture (objets arrondis et métadonnées), en To de
  1024 Go, d'après `usage_daily`. Un jour sans relevé est signalé (« 2 jours sans relevé ») et la
  moyenne est calculée sur les jours relevés. Un bucket importé ou retiré en cours de mois
  compte pour les jours où il était suivi.
- **Prix de vente** (page du client, euros HT par mois) : forfait par poste, prix par To de
  stockage, minimum facultatif. Montant = forfait × postes facturés + prix par To × volume
  moyen du mois, puis le minimum s'il est plus élevé. Un poste est facturé s'il a au moins un
  bucket du client suivi pendant le mois, même une partie du mois. Le volume facturé est le
  volume moyen du mois (somme, pour chaque bucket, de sa moyenne au prorata des jours où il
  était suivi). Sans prix, le rapport est produit sans la section montant. Le changement de
  prix suit le circuit habituel : aperçu (ancien et nouveau prix), saisie du code du client,
  écriture, relecture, ligne d'audit avec l'ancienne et la nouvelle valeur ; refus si le prix a
  changé depuis l'aperçu.
- **Coût Wasabi** du client : la formule de la vue d'ensemble appliquée jour par jour au mois ;
  le complément jusqu'à 1 To d'un compte sous le minimum est partagé entre les clients au
  prorata de leur stockage actif du jour. La somme des parts des clients est le coût du compte.
  La marge n'est calculée que si le tarif Wasabi des réglages est en euros.
- La dernière utilisation des clés est celle lue chez Wasabi par la page du bucket ou la
  confirmation d'installation, gardée en base avec sa date : le rapport ne lit rien chez Wasabi.

**Production.** Un mois non terminé se prévisualise (« mois non terminé ») mais ne se produit
pas en PDF. Chaque PDF produit laisse une ligne dans `report_issued` (client, mois, version,
langue, numéro de version, empreinte SHA-256 du fichier, comment, opérateur, date) et une ligne
au journal d'audit ; la console ne garde pas le fichier. Produire à nouveau le même mois donne
« version 2 » (un relevé arrivé en retard peut changer les chiffres). Le pied de page porte
l'empreinte SHA-256 du **contenu** du rapport (un fichier ne peut pas contenir sa propre
empreinte) ; celle du fichier est sur la page du client. Le PDF ne dépend que des données, de
la date d'émission (le jour) et du numéro de version : la console et la commande produisent le
même fichier.

**Tous les clients du mois.** *Télécharger les rapports du mois* (page Rapports) produit en une
fois la version client de chaque client ayant un bucket suivi ce mois-là, dans un zip (un PDF
par client, `<code client>-<mois>.pdf`), prêt à envoyer à la main. La version interne n'y est
jamais. L'envoi par e-mail viendra dans une évolution à part.

**Commande.** Sans ouvrir la console (elle ne lit que la base). La version client ne demande
rien ; la version interne (`--internal` : coûts, marge, clés, notes) demande le mot de passe
maître, saisi au terminal sans écho : refusé ou absent (tâche planifiée), rien n'est produit ni
noté au journal :

```sh
kura-ctl report --client acme --month 2026-11 [--internal] [--lang fr|en] [-o rapport.pdf] [--data <dossier>]
kura-ctl report --all --month 2026-11 [--lang fr|en] [-o rapports-2026-11.zip]
```

**En-tête de l'entreprise** (Réglages › En-tête des rapports) : logo PNG ou JPEG de 500 Ko au
plus (2000 pixels de côté au plus), gardé dans la base, et raison sociale, adresse, téléphone,
e-mail, SIRET et site web, chacun facultatif ; sans logo, l'en-tête est en texte seul. Le logo
est intégré au PDF par `internal/pdf` avec la bibliothèque standard de Go (transparence aplatie
sur fond blanc) : aucune dépendance ajoutée. Chaque changement laisse une ligne d'audit.

**Confidentialité.** Aucun secret dans le rapport, quelle que soit la version ; aucun nom de
fichier ni chemin sauvegardé ; le rapport ne nomme que le client demandé (un bucket d'un autre
client, même sur un poste de même nom, est exclu). La version client ne contient ni coût
Wasabi, ni marge, ni note de poste, ni identifiant de clé : un test le vérifie sur le texte du
PDF, en français et en anglais.

## Certificats de PRA (EVO-22)

Après un test de restauration (`kura-agent verify --certificate`, ou chaque test planifié avec
`verify.certificate: true`), le poste écrit un **certificat de PRA** signé : date du test,
résultat, RPO tiré de l'historique des sauvegardes, RTO mesuré, périmètre, contrôles des jobs et
des préparations (format `kura-pra` v1, voir le README de kura-agent). La signature Ed25519 se
fait avec la clé privée du poste, rangée dans son coffre sous le nom `pra-signing`.

**Clé de signature d'un poste** (lot 2). La console tire la clé (`crypto/ed25519`) et la remet
dans le paquet `.kura` chiffré ; elle ne garde que la **clé publique** et son empreinte
(`SHA256:…`, la même que celle qu'affiche `kura-agent certificate --public-key` sur le poste),
pour vérifier plus tard les certificats importés. La clé vient :

- de chaque paquet d'**installation complète** (le kit livre kura-agent 0.27 ou plus) ;
- d'un paquet « **clé seule** », si la case est cochée (par défaut) ;
- d'un paquet « **clé de signature seule** » (page du bucket, onglet Poste et clés), pour un
  poste déjà installé en 0.27 ou plus : nom du bucket à retaper, mot de passe affiché une fois,
  téléchargement unique dans les 30 minutes, `kura-agent import` sur le poste ; ni la clé
  Wasabi ni la configuration du poste ne changent, aucune écriture chez Wasabi.

La clé d'un paquet **entre en service au téléchargement** du paquet (ou du kit) : la précédente
devient « remplacée », reste en base et vaudra pour les certificats signés pendant sa période
de service. Un paquet jamais téléchargé laisse sa clé « jamais en service ». *Révoquer* (nom
du bucket à retaper) retire toute valeur à une clé, certificats antérieurs compris : clé
perdue, poste compromis ; remettre ensuite un paquet « clé de signature seule » pour que le
poste signe de nouveau. Chaque génération, mise en service et révocation laisse une ligne
d'audit avec l'empreinte, jamais la clé privée.

**Importer un certificat** (lot 3). Onglet Historique du bucket › *Importer un certificat de
PRA* : déposer le fichier `.kura-pra.json` du poste (`kura-agent certificate --last` donne son
chemin) ou coller son contenu. La console vérifie, avec le code de kura-agent (`pkg/pra`) :

- le format `kura-pra` et sa version ;
- la signature, par une clé de signature **de ce poste**, jamais révoquée, et **en service à la
  date du test** (entre sa mise en service et son remplacement) ;
- le bucket et le nom du poste (casse ignorée) ; un bucket sans nom de poste dans la console
  est refusé. kura-agent inscrit le nom d'hôte du poste (Windows : « Nom de l'appareil ») ; si le
  nom saisi à la création du bucket est différent, le corriger dans l'onglet *Poste et clés* de
  la page du bucket (*Nom du poste*, confirmation par le nom du bucket, ligne d'audit avec
  l'ancien et le nouveau nom ; rien n'est écrit chez Wasabi), puis importer de nouveau ;
- que ce test (`run_id`) n'a pas déjà été importé pour ce poste ;
- que la date du test n'est ni dans le futur (5 minutes d'avance tolérées pour l'horloge du
  poste) ni vieille de plus de 90 jours ;
- que le numéro ne contient que `[A-Za-z0-9._-]` et que le nom du poste n'a ni caractère de
  contrôle ni séparateur de chemin (`pkg/pra` de kura-agent 0.28).

Un certificat refusé n'est pas gardé, et la page dit pourquoi. Accepté, un **aperçu** montre
la date et le résultat du test, le RPO (dernière sauvegarde réussie avant le test, taux de
réussite et plus long écart sur 30 jours) et le RTO (durée du test, volume relu, débit,
restauration complète estimée), et les jobs « réussis » dont **aucun fichier n'a été contrôlé
dans son contenu** (fichiers chiffrés vérifiés en structure seule, ou taille seule ;
`content_unchecked`, kura-agent 0.28) ; l'import se confirme en retapant le nom du bucket et laisse
une ligne d'audit avec l'empreinte du certificat (SHA-256 des octets signés). La console garde
le fichier tel quel (il ne contient aucun secret), pour le PDF du lot 4 et le rapport mensuel
(EVO-13, lot 3). Rien n'est écrit chez Wasabi ni sur le poste.

L'onglet Historique liste les certificats importés ; l'en-tête du bucket montre la date du
dernier test certifié. La vue d'ensemble signale :

- **certificat trop ancien** : le dernier test certifié a plus que la fréquence du test du poste
  (`verify.every` de sa configuration) plus 7 jours, ou plus de 90 jours sans test planifié ;
- **aucun certificat** : un poste qui a une clé de signature en service depuis plus que ce
  seuil, sans certificat importé. Un poste sans clé de signature n'est pas signalé : il ne peut
  pas en produire ;
- **certificats écartés** : un certificat signé par une clé **révoquée** ne compte plus, sur la
  page du bucket, dans la vue d'ensemble et dans le rapport mensuel (même règle,
  `internal/certificat`). Le dernier test retenu est le plus récent d'une clé valable ; s'il n'en
  reste aucun, alerte « certificats de PRA écartés : clé de signature révoquée le … ; aucun test
  valable depuis ». Un poste dont la seule clé est révoquée est signalé aussi. Dans la liste, la
  ligne porte « clé révoquée » ; le certificat reste en base et téléchargeable (historique) ;
- **console en retard sur l'agent** (gravité « info ») : le dernier certificat du poste vient
  d'un kura-agent d'une série plus récente que celle de la console (`AgentSeries`), arrivé là
  par `self-update`. La console lit le certificat avec le code de sa série et en ignore les
  champs ajoutés depuis : « certificat produit par kura-agent 0.29.0, console en série 0.28 :
  des informations du certificat peuvent manquer ; mettre à jour kura-ctl », avec un lien vers
  les versions de kura-ctl. Le même avertissement figure dans l'aperçu de l'import et sur la page
  du bucket ; il ne bloque rien et n'apparaît ni dans le PDF du certificat ni dans la version
  client du rapport mensuel.

Le nom des fichiers téléchargés (PDF, certificat joint) ne garde que `[A-Za-z0-9._-]` du numéro.

**PDF du certificat** (lot 4). Lien *PDF* de chaque certificat dans l'onglet Historique. Le PDF
est produit à la demande (jamais gardé) et porte :

- l'en-tête de l'entreprise (logo et coordonnées, Réglages › En-tête des rapports, comme le
  rapport mensuel ; marque « Sauvegarde Kura » selon le même réglage) ;
- la mention « Ce certificat atteste qu'un test de restauration a été exécuté par l'agent Kura
  sur le poste X, avec la clé de ce poste. Il ne remplace pas un audit sur place. » ;
- le résultat du test, le RPO, le RTO, le périmètre (jobs, exclusions), les contrôles des jobs
  (dont « contenu d'aucun fichier contrôlé », kura-agent 0.28) et des préparations, les versions des logiciels du poste ;
- les réglages du bucket au **dernier relevé** de la console, avec sa date (pas forcément celle
  du test) : versionnement, Object Lock, durée des anciennes versions, refus de suppression des
  versions, écarts au modèle ;
- un encadré **Vérification** : empreinte de la clé du poste, empreinte du certificat, date de
  la vérification. La signature est revérifiée à chaque production avec la clé publique de la
  base : un échec, ou une clé révoquée depuis, s'affiche en tête du PDF.

Le certificat signé (`<numéro>.kura-pra.json`) est **joint au PDF** (panneau des pièces jointes
du lecteur) : `kura-agent certificate --verify <fichier> --key <clé publique>` le revérifie hors
de la console. `internal/pdf` écrit la pièce jointe (`EmbeddedFiles`) sans dépendance. Chaque
production laisse une ligne d'audit.

## Sécurité

- **Écoute locale uniquement** (`127.0.0.1`) et contrôle de l'en-tête `Host` : une page
  d'un autre site qui ferait pointer un nom de domaine vers la machine (DNS rebinding)
  est refusée.
- **Nom d'hôte aléatoire** à chaque lancement (`kura-<aléa>.localhost`) : un cookie ne
  tient pas compte du port, et un cookie posé pour `127.0.0.1` serait aussi envoyé à
  tout autre service local (serveur de développement, page servie par un autre
  utilisateur de la machine). Sous un nom que lui seul connaît, le cookie de session ne
  part que vers la console. Avec `--plain-host`, cette protection disparaît : ne pas
  visiter d'autre service local pendant que la console est déverrouillée.
- **Clé d'administration chiffrée** dans le trousseau du système (Gestionnaire
  d'identification Windows, Trousseau macOS, Secret Service sous Linux) : AES-256-GCM,
  clé dérivée du mot de passe maître par PBKDF2-SHA256 (600 000 itérations). La clé
  Wasabi n'est déchiffrée qu'en mémoire, tant que la console est déverrouillée.
- **Clé healthchecks** (EVO-05) en lecture seule seulement, chiffrée avec la clé
  d'administration ; appels en HTTPS seulement, depuis le serveur de la console (la politique
  de sécurité du contenu du navigateur ne change pas). La console ne garde ni URL de ping ni
  UUID de check, seulement le `unique_key`, qui ne permet pas de pinguer.
- **Une seule session** : cookie `HttpOnly`, `SameSite=Strict` ; jeton anti-CSRF sur
  chaque formulaire ; contrôle de l'origine des requêtes ; politique de sécurité du
  contenu sans script en ligne ; page non intégrable dans un cadre.
- **Verrouillage** après 30 minutes d'inactivité, ou par le bouton *Verrouiller* : la
  console abandonne le client Wasabi et annule toutes les tâches en cours. Go ne permet
  pas d'effacer la mémoire de façon garantie : une copie de la clé peut y subsister
  jusqu'à ce que le ramasse-miettes la réutilise.
- **Mots de passe** : un essai à la fois, 1 s d'attente après un échec, puis blocage
  après 5 échecs (1 minute, doublé à chaque nouveau blocage, 1 h au plus).
- **Mot de passe maître oublié** : `kura-ctl --reset` efface la clé du trousseau ; il
  suffit de la ressaisir avec un nouveau mot de passe. Les données de la base
  (buckets, historique, journal) sont conservées.

**Linux** : la console a besoin d'un service de trousseau (Secret Service : GNOME
Keyring, KWallet…). Sur un serveur sans interface ou sous WSL, elle le signale dès la
configuration.

La base (`kura-ctl.db`, SQLite) ne contient aucun secret : codes clients et prix de vente,
réglages relevés, historique d'usage, adresse de l'API healthchecks, `unique_key` et dernier
état du check de chaque poste, en-tête et logo des rapports, empreintes des rapports
produits, clés publiques de signature des certificats de PRA (jamais leur clé privée),
certificats de PRA importés (signés par le poste, sans secret), journal d'audit.

## Interface

La console suit un seul jeu de couleurs et de composants (EVO-35), défini en tête de
`internal/web/static/app.css` : variables pour le thème clair, le thème sombre (automatique,
selon le système) et l'impression ; aucune couleur ailleurs dans la feuille (test
`TestCSSColorsOnlyInRoot`). Les courbes lisent ces mêmes variables.

- **Barre latérale** : Vue d'ensemble, Clients, Buckets, Rapports, puis Journal et Réglages ;
  en bas, « Verrouiller » et la version. Sous 900 px de large, elle devient une barre du haut.
- **Fil d'Ariane** en tête des pages d'un bucket (configuration du poste, correction,
  retrait, paquet, fiche) et d'un client.
- **Première ouverture et déverrouillage** : page centrée avec le logotype, sans menu ; le
  rappel « écoute sur 127.0.0.1 uniquement · aucune écriture chez Wasabi sans aperçu ni
  confirmation » n'est plus répété sur chaque page.
- **Vue d'ensemble** : bandeau « cette nuit » avec un anneau (postes dont la dernière
  sauvegarde est réussie, sur les postes suivis par healthchecks) et les chiffres du compte ;
  liste **À traiter** (postes en défaut, puis alertes par gravité, chaque ligne avec un lien
  vers l'endroit où agir : état de la sauvegarde, réglages `#ecarts`, usage `#usage`, clés)
  ou « rien à traiter » ; une **carte par client** (postes, facturé, coût mensuel,
  suivi, écarts, bande des 30 derniers jours) ; tableau des buckets réduit à six colonnes ;
  formule du coût repliée sous la courbe.
- **Clients** (`/clients`) : les mêmes cartes, clients avec un poste en défaut en tête. La page
  d'un client montre un bandeau d'état, une carte par bucket, puis prix et rapports.
- **Page d'un bucket** : bandeau d'état (dernière sauvegarde, réglages, clés, fiche, facturé)
  puis onglets *État*, *Réglages*, *Poste et clés*, *Fiche*, *Usage*, *Historique* (changements
  d'état healthchecks). Les onglets se commandent au clavier (flèches, Début, Fin) et l'adresse
  garde l'onglet ouvert (`#onglet-reglages`, `#ecarts`, `#cles`, `#fiche`, `#usage`…) : après une écriture, la console
  revient sur l'onglet d'où elle est partie. *Retirer de la console* est en bas de *Réglages*.
- **États** : pastille d'un mot avec un point (`ok`, `haute`, `moyenne`, `info`…), jamais la
  couleur seule. Un poste en échec (« Échec ou absente », « en défaut », « en échec ») est en
  rouge, comme un écart critique. **Notices** en tête de page avec un bord gauche coloré.
- **Boutons** : principal (bleu) pour lire ou préparer, secondaire (contour) pour les
  relectures comme « Actualiser » ou « Relever les réglages », rouge pour désactiver ou
  supprimer. L'orangé est réservé aux écritures chez Wasabi : chaque formulaire qui écrit
  (correction d'un réglage, création d'un bucket, d'une clé ou d'un kit, confirmation
  d'installation) est dans un **encadré d'écriture** orangé, avec le nom du bucket à retaper ;
  le bouton de correction s'appelle « Écrire chez Wasabi ». Un encadré qui n'écrit rien (par
  exemple l'installation complète tant que la configuration du poste manque) reste neutre. Le retrait, qui n'écrit rien chez
  Wasabi, est dans un encadré rouge. Le mot de passe d'un paquet, affiché une fois, est dans un
  encadré à part.
- **Courbes** : moins de 7 jours relevés, la page le dit au lieu d'afficher un cadre vide.
  Sur la vue d'ensemble, chaque bucket remplit la bande entre sa courbe et celle du bucket
  précédent : les aires empilées ne se superposent pas.
- **PDF** (fiche de restauration, recueil, consigne de garde des clés, rapport mensuel) : titres
  de section et en-têtes de tableau en pétrole, avertissements en ambre, bande en haut de page,
  filet de pied de page ; petite marque « Sauvegarde Kura » en haut à droite, à retirer dans
  *Réglages › En-tête des rapports* (case cochée par défaut). Le nombre de pages ne change pas.
- **Logotype** : un kura (entrepôt) en trois traits, `static/kura.svg` et
  `static/favicon.svg` ; dessin de travail, à remplacer dans ces deux fichiers.

| Vue d'ensemble | Page d'un bucket |
| --- | --- |
| ![Vue d'ensemble](docs/captures/vue-ensemble.png) | ![Page d'un bucket](docs/captures/bucket.png) |
| **Thème sombre** | **Déverrouillage** |
| ![Thème sombre](docs/captures/vue-ensemble-sombre.png) | ![Déverrouillage](docs/captures/deverrouillage.png) |
| **Encadré d'écriture** | **Fiche de restauration (PDF)** |
| ![Encadré d'écriture](docs/captures/ecriture.png) | ![Fiche de restauration en PDF](docs/captures/fiche-pdf.png) |

Captures de l'essai dans le navigateur (compte Wasabi factice), à refaire à chaque lot.

## Développement

Go 1.27. Dépendances : AWS SDK for Go v2 (client S3 seul), `modernc.org/sqlite`
(SQLite en Go pur, sans CGO), `github.com/zalando/go-keyring`.

```sh
go test ./...                 # pilote SQLite de production (modernc)
go test -tags mattn ./...     # variante avec github.com/mattn/go-sqlite3 (CGO)
go run ./cmd/kura-ctl --data ./tmp
```

Essai dans un vrai navigateur (Chromium, avec Playwright installé), sur un compte
Wasabi factice :

```sh
KURA_E2E=/tmp/kura-e2e go test -count=1 -run TestServeForBrowser ./internal/web/ &
node scripts/e2e-browser.js /tmp/kura-e2e
```

Les binaires publiés sont compilés avec `CGO_ENABLED=0` pour Windows, macOS
(arm64, amd64) et Linux.

**Suivre kura-agent.** Chaque release de kura-agent est reprise dans la version suivante de
kura-ctl (série livrée par le kit, formats lus par la console). Trois rappels, aucun blocage :

- Dependabot vérifie les modules Go **chaque jour** ; la PR qui monte kura-agent d'une série
  échoue exprès sur `TestAgentSeriesMatchesGoMod` et sert de point de départ ;
- `TestAgentFormats` liste les champs de configuration, de paquet et de certificat ajoutés,
  retirés ou changés par la nouvelle série, à reprendre dans la console ou à ignorer
  (`internal/kit/testdata/agent-formats.txt`) ;
- le workflow « Nouvelle version » affiche un avertissement quand une série de kura-agent plus
  récente que celle de la console est publiée.

La console elle-même signale un certificat produit par un kura-agent plus récent qu'elle (voir
[Certificats de PRA](#certificats-de-pra-evo-22)).

Arborescence :

| Paquet | Rôle |
|---|---|
| `cmd/kura-ctl` | point d'entrée, options, ouverture du navigateur |
| `internal/secrets` | coffre : mot de passe maître et clé d'administration dans le trousseau |
| `internal/store` | base SQLite : clients, buckets, usage quotidien, clés des postes, configurations des postes, journal d'audit |
| `internal/wasabi` | lecture des réglages S3, API Stats, modèle de réglages et audit |
| `internal/jobs` | relevés (réglages, usage), actualisation quotidienne, synthèse et alertes |
| `internal/poste` | configuration du poste : modèle, vérification (code de l'agent et règles de la console) |
| `internal/kit` | kit d'installation (Windows, Ubuntu, Debian) : kura-agent et CLI AWS en cache, zip |
| `internal/fiche` | fiche de restauration et consigne de garde des clés (contenu, Markdown, PDF, recueil par client, fichiers témoins age), vérification des champs libres |
| `internal/pdf` | écriture de PDF simples (A4, polices standard, texte WinAnsi), sans dépendance |
| `internal/web` | serveur local, sessions, pages (htmx, Chart.js embarqués) |

## Licences tierces

Voir [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

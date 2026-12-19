package fiche

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/E-C-G/kura-agent/pkg/config"
	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/store"
	"github.com/E-C-G/kura-ctl/internal/wasabi"
)

// Input : ce que la console sait du poste, à la génération.
type Input struct {
	Bucket     store.Bucket
	ClientName string
	Config     store.PosteConfig // configuration du poste en base (obligatoire)
	Checked    poste.Checked     // la même, vérifiée (poste.Check)
	Settings   *wasabi.Settings  // réglages du bucket au dernier relevé ; nil : jamais relevés
	Keys       []store.AccessKey // clés du poste créées par la console
	Notes      store.PosteNotes  // champs complémentaires du poste
	Editor     string            // contact de l'éditeur (réglages de la console)
	AccountID  string            // compte Wasabi ; vide : inconnu
	Now        time.Time
	Lang       Lang
}

// ErrNoConfig : poste sans configuration en base (installé avant le lot 6 de la console,
// ou jamais préparé) : la fiche est refusée jusqu'à l'import de sa configuration.
var ErrNoConfig = errors.New("configuration du poste absente de la console : importer d'abord la configuration du poste")

// Fingerprint : empreinte de ce que la fiche décrit (configuration, bucket et ses
// réglages, clés du poste, champs complémentaires). Elle ne dépend ni de la date ni de
// la langue : deux fiches de même empreinte disent la même chose.
func Fingerprint(in Input) string {
	h := sha256.New()
	w := func(parts ...any) { fmt.Fprintln(h, parts...) }
	w("config", poste.TextSHA256(in.Config.YAML))
	w("bucket", in.Bucket.Name, in.Bucket.Region, wasabi.S3Endpoint(in.Bucket.Region), in.Bucket.Platform, in.Bucket.Poste, in.Bucket.ClientCode, in.ClientName, in.AccountID)
	if s := in.Settings; s != nil {
		w("versioning", s.Versioning)
		w("object_lock", s.ObjectLock.Enabled, s.ObjectLock.Mode, s.ObjectLock.Days)
		w("lifecycle", s.Lifecycle.Present, s.Lifecycle.NoncurrentDays, s.Lifecycle.ExpiresCurrentDays)
		names := make([]string, 0, len(s.ReadErrors))
		for k := range s.ReadErrors {
			names = append(names, k)
		}
		sort.Strings(names)
		w("unread", strings.Join(names, ","))
	}
	for _, k := range liveKeys(in.Keys) {
		w("key", k.ID, k.Status, k.CredentialName)
	}
	n := in.Notes
	w("notes", n.ContactName, n.ContactPhone, n.KeyHolders, n.KeyLocations, n.RestoreNotes)
	w("editor", in.Editor)
	return hex.EncodeToString(h.Sum(nil))
}

// liveKeys : clés du poste encore utilisables ou réactivables (ni supprimées).
func liveKeys(keys []store.AccessKey) []store.AccessKey {
	var out []store.AccessKey
	for _, k := range keys {
		if k.Status != store.KeyDeleted {
			out = append(out, k)
		}
	}
	return out
}

// Build : la fiche de restauration du poste.
func Build(in Input) (Doc, error) {
	if in.Config.YAML == "" || in.Checked.Config == nil {
		return Doc{}, ErrNoConfig
	}
	l := in.Lang
	if l == "" {
		l = FR
	}
	b, cfg := in.Bucket, in.Checked.Config
	sh := shellOf(b.Platform)
	name := b.Poste
	if name == "" {
		name = b.Name
	}
	d := Doc{Lang: l, Fingerprint: Fingerprint(in)}
	d.Title = l.pick("Fiche de restauration · ", "Restore sheet · ") + name
	d.Subtitle = l.pick("À ranger hors du poste (classeur papier, coffre numérique du client). Elle aide à restaurer sans donner à elle seule l'accès aux données.",
		"Keep it away from the computer (paper binder, the client's digital vault). It helps restore the data without granting access to it on its own.")
	client := b.ClientCode
	if in.ClientName != "" && in.ClientName != b.ClientCode {
		client = in.ClientName + " (" + b.ClientCode + ")"
	}
	audited := l.pick("jamais relevés", "never read")
	if in.Settings != nil && !in.Settings.ReadAt.IsZero() {
		audited = dateTime(l, in.Settings.ReadAt)
	}
	d.Meta = []Meta{
		{l.pick("Client", "Client"), client},
		{l.pick("Poste", "Computer"), name},
		{l.pick("Système", "System"), platformLabel(l, b.Platform)},
		{l.pick("Bucket", "Bucket"), b.Name},
		{l.pick("Fiche du", "Sheet dated"), dateTime(l, in.Now)},
		{l.pick("Configuration décrite", "Configuration described"), l.pick("enregistrée dans la console le ", "saved in the console on ") + dateTime(l, in.Config.UpdatedAt)},
		{l.pick("Réglages du bucket", "Bucket settings"), l.pick("relevés le ", "read on ") + audited},
		{l.pick("Empreinte", "Fingerprint"), FingerprintShort(d.Fingerprint)},
	}
	consoleSHA := poste.TextSHA256(in.Config.YAML)
	switch {
	case in.Config.PosteSHA == "":
		d.Banners = append(d.Banners, l.pick(
			"configuration installée sur le poste inconnue de la console : importer la configuration du poste avant d'imprimer.",
			"the configuration installed on the computer is unknown to the console: import the computer's configuration before printing."))
	case in.Config.PosteSHA != consoleSHA:
		d.Banners = append(d.Banners, l.pick(
			"configuration du poste modifiée depuis, importer la configuration avant d'imprimer.",
			"the computer's configuration has changed since; import the configuration before printing."))
	}
	if in.Settings == nil {
		d.Banners = append(d.Banners, l.pick(
			"réglages du bucket jamais relevés : « Relever les réglages » sur la page du bucket avant d'imprimer.",
			"bucket settings never read: use “Relever les réglages” on the bucket page before printing."))
	}
	d.Footer = l.pick(
		"Fiche produite par kura-ctl hors ligne, à partir de la configuration prévue : la console ne lit jamais le contenu du bucket. Empreinte complète : ",
		"Sheet produced offline by kura-ctl from the planned configuration: the console never reads the bucket's content. Full fingerprint: ") + d.Fingerprint

	encrypted := encryptions(cfg)
	dbs := dbExports(cfg)
	dockers := dockerPreps(cfg)

	// 1. Avant de commencer (première page).
	s := d.add("avant", l.pick("Avant de commencer", "Before you start"))
	need := []string{l.pick(
		"une clé du poste : celle encore présente sur le poste, ou un paquet « clé seule » créé par l'éditeur dans la console kura-ctl (Clés du poste) ;",
		"a key for this computer: the one still on the computer, or a “key only” package created by the publisher in the kura-ctl console (Clés du poste);")}
	if len(encrypted) > 0 {
		need = append(need, l.pick(
			"pour les données chiffrées : la clé privée age ou gpg du client (voir « Ce qu'il faut avoir »).",
			"for encrypted data: the client's age or gpg private key (see “What you need”)."))
	}
	s.para(l.pick("Pour restaurer, il faut deux choses en plus de cette fiche :", "To restore, you need two things besides this sheet:")).list(need...)
	s.para(l.pick(
		"La fiche décrit ce qui est prévu par la configuration du poste, pas ce qui est réellement dans le bucket. Elle ne contient aucun secret : ni clé secrète, ni mot de passe, ni clé privée.",
		"The sheet describes what the computer's configuration plans, not what is actually in the bucket. It contains no secret: no secret key, no password, no private key."))
	s.para(l.pick(
		"Si la console de l'éditeur est elle-même perdue : réinstaller kura-ctl sur un autre poste de l'éditeur, saisir la clé d'administration Wasabi (utilisateur kura-ctl-admin) et choisir un nouveau mot de passe maître, importer le bucket "+b.Name+" puis créer un paquet « clé seule » pour ce poste.",
		"If the publisher's console itself is lost: reinstall kura-ctl on another of the publisher's computers, enter the Wasabi administration key (user kura-ctl-admin), choose a new master password, import bucket "+b.Name+", then create a “key only” package for this computer."))
	if sh.windows {
		s.para(l.pick(
			`Commandes : invite de commandes « Exécuter en tant qu'administrateur ». kura-agent est installé dans C:\Program Files\Kura. Remplacer les valeurs entre < > ; la date s'écrit AAAA-MM-JJ (fin de journée) ou "AAAA-MM-JJ HH:MM".`,
			`Commands: command prompt “Run as administrator”. kura-agent is installed in C:\Program Files\Kura. Replace the values between < >; the date is written YYYY-MM-DD (end of day) or "YYYY-MM-DD HH:MM".`))
	} else {
		s.para(l.pick(
			`Commandes : terminal, avec sudo. Remplacer les valeurs entre < > ; la date s'écrit AAAA-MM-JJ (fin de journée) ou "AAAA-MM-JJ HH:MM".`,
			`Commands: terminal, with sudo. Replace the values between < >; the date is written YYYY-MM-DD (end of day) or "YYYY-MM-DD HH:MM".`))
	}

	// 2. Où sont les sauvegardes.
	account := in.AccountID
	if account == "" {
		account = l.pick("voir Réglages dans la console kura-ctl", "see Réglages in the kura-ctl console")
	}
	d.add("ou", l.pick("Où sont les sauvegardes", "Where the backups are")).table(
		[]string{l.pick("Élément", "Item"), l.pick("Valeur", "Value")},
		[][]string{
			{l.pick("Fournisseur", "Provider"), "Wasabi (S3)"},
			{l.pick("Région", "Region"), regionOr(b.Region)},
			{l.pick("Point d'accès", "Endpoint"), wasabi.S3Endpoint(b.Region)},
			{"Bucket", b.Name},
			{l.pick("Compte Wasabi", "Wasabi account"), account},
		})

	// 3. Ce qui est gardé et combien de temps.
	s = d.add("garde", l.pick("Ce qui est gardé et combien de temps", "What is kept and for how long"))
	keepRows, keepDays := retentionRows(l, in.Settings)
	s.table([]string{l.pick("Réglage", "Setting"), l.pick("Au dernier relevé", "At last reading")}, keepRows)
	if keepDays > 0 {
		s.para(fmt.Sprintf(l.pick(
			"Chaque version remplacée ou supprimée reste récupérable %d jours, puis le cycle de vie du bucket l'efface : au-delà, il ne reste rien de cette version. Une restauration « à une date » ne peut remonter que %d jours en arrière.",
			"Each replaced or deleted version can be recovered for %d days, then the bucket's lifecycle erases it: after that, nothing of that version remains. A restore “as of a date” can go back %d days at most."), keepDays, keepDays))
	} else {
		s.warn(l.pick(
			"durée de conservation des anciennes versions inconnue (réglages jamais relevés ou cycle de vie absent) : voir la page du bucket dans la console.",
			"retention of old versions unknown (settings never read, or no lifecycle): see the bucket page in the console."))
	}

	// 4. Plan du bucket.
	rows := [][]string{}
	freq := schedule(l, cfg.Schedule)
	for _, j := range cfg.Jobs {
		origin := sh.path(j.Source)
		if j.Prepare != "" {
			origin = l.pick("préparation ", "preparation ") + j.Prepare + " (" + sh.staging(j.Prepare) + ")"
		}
		rows = append(rows, []string{jobLabel(j), origin, j.Destination + "/", excludes(l, j.Exclude), freq})
	}
	d.add("plan", l.pick("Plan du bucket", "Bucket layout")).
		para(l.pick("Un job copie un dossier du poste sous un préfixe du bucket : le fichier D/F du dossier arrive en <préfixe>/D/F.",
			"A job copies a folder of the computer under a bucket prefix: file D/F of the folder lands at <prefix>/D/F.")).
		table([]string{"Job", l.pick("Dossier sur le poste", "Folder on the computer"), l.pick("Préfixe dans le bucket", "Bucket prefix"),
			l.pick("Exclusions principales", "Main exclusions"), l.pick("Fréquence", "Frequency")}, rows)

	// 5. Préparations.
	if preps := preparations(l, sh, cfg); len(preps) > 0 {
		d.add("preparations", l.pick("Préparations", "Preparations")).
			para(l.pick("Avant les jobs, kura-agent prépare des fichiers dans sa zone de préparation (archive, export de base, volume Docker, chiffrement) ; un job les envoie sous son préfixe.",
				"Before the jobs, kura-agent prepares files in its staging area (archive, database export, Docker volume, encryption); a job sends them under its prefix.")).
			table([]string{l.pick("Préparation", "Preparation"), l.pick("Contenu", "Content"), l.pick("Envoyée par", "Sent by"), l.pick("Fichiers dans le bucket", "Files in the bucket")}, preps)
	}

	// 6. Ce qu'il faut avoir.
	s = d.add("avoir", l.pick("Ce qu'il faut avoir", "What you need"))
	var keyRows [][]string
	for _, k := range liveKeys(in.Keys) {
		keyRows = append(keyRows, []string{k.ID, keyStatus(l, k), date(l, k.CreatedAt), "credential:" + k.CredentialName})
	}
	s.para(l.pick("Clé du poste (identifiant d'accès seulement, pour la reconnaître ; la clé secrète n'est que sur le poste) :",
		"Computer key (access key ID only, to recognise it; the secret key is only on the computer):"))
	if len(keyRows) == 0 {
		s.para(l.pick("aucune clé créée par la console : clé posée à la main sur le poste, ou poste pas encore installé.",
			"no key created by the console: key set by hand on the computer, or computer not installed yet."))
	}
	s.table([]string{l.pick("Identifiant d'accès", "Access key ID"), l.pick("État", "Status"), l.pick("Créée le", "Created"), l.pick("Nom dans le coffre du poste", "Name in the computer's vault")}, keyRows)
	s.para(l.pick(
		"Clé neuve : dans la console kura-ctl, page du bucket "+b.Name+", « Clés du poste », créer un paquet « clé seule ». Le mot de passe du paquet s'affiche une seule fois et se transmet par un autre chemin que le fichier ; le paquet s'ouvre sur le poste pendant 72 heures.",
		"New key: in the kura-ctl console, bucket page "+b.Name+", “Clés du poste”, create a “key only” package. The package password is shown once and must travel by another channel than the file; the package opens on the computer for 72 hours."))
	if len(encrypted) > 0 {
		var recRows [][]string
		for _, e := range encrypted {
			for _, r := range e.Recipients {
				recRows = append(recRows, []string{e.ID, e.Type, r})
			}
		}
		s.para(l.pick("Clés privées du chiffrement : les fichiers chiffrés ne s'ouvrent qu'avec la clé privée qui correspond à l'une de ces clés publiques. Ni le poste, ni la console, ni l'éditeur ne la détiennent.",
			"Encryption private keys: encrypted files only open with the private key matching one of these public keys. Neither the computer, the console nor the publisher holds it.")).
			table([]string{l.pick("Préparation", "Preparation"), l.pick("Format", "Format"), l.pick("Clé publique ou empreinte", "Public key or fingerprint")}, recRows)
		holders := orUnknown(l, in.Notes.KeyHolders)
		where := orUnknown(l, in.Notes.KeyLocations)
		s.list(l.pick("Détenteurs des clés privées : ", "Private key holders: ")+holders, l.pick("Où le client dit les garder : ", "Where the client says they are kept: ")+where)
	}
	if len(dbs) > 0 {
		var names []string
		for _, p := range dbs {
			if p.Password != "" {
				names = append(names, p.ID+" ("+p.Password+")")
			}
		}
		item := l.pick("Mots de passe des bases : les comptes administrateurs des serveurs de bases (postgres, root, sa) pour recharger un export, gardés par le client.",
			"Database passwords: the database servers' administrator accounts (postgres, root, sa) to reload an export, kept by the client.")
		if len(names) > 0 {
			item += l.pick(" Le rôle de sauvegarde de kura-agent est à recréer sur un serveur neuf ; son mot de passe est dans le coffre du poste : ",
				" kura-agent's backup role must be recreated on a new server; its password is in the computer's vault: ") + strings.Join(names, ", ") + "."
		}
		s.list(item)
	}

	// 7. Procédures.
	n := 0
	proc := func(id, fr, en string) section {
		n++
		return d.add(id, fmt.Sprintf("%s %d · %s", l.pick("Procédure", "Procedure"), n, l.pick(fr, en)))
	}
	agent, dest, at := sh.agent(), sh.restoreDir(l), dateHolder(l)
	regular := regularJobs(cfg)

	s = proc("fichier", "Retrouver un fichier ou un dossier supprimé", "Recover a deleted file or folder")
	s.para(l.pick("Le chemin à donner est celui du fichier sur le poste, sous la source d'un job. Rien n'est écrit dans le bucket.",
		"Give the file's path on the computer, under a job's source. Nothing is written to the bucket."))
	for _, j := range regular {
		f := sh.join(j.Source, l.pick("<dossier>", "<folder>"), l.pick("<fichier>", "<file>"))
		dir := sh.join(j.Source, l.pick("<dossier>", "<folder>"))
		s.code(jobLabel(j)+" · "+sh.path(j.Source),
			agent+" restore "+sh.quote(f)+" --versions",
			agent+" restore "+sh.quote(dir)+" --list --at "+at,
			agent+" restore "+sh.quote(dir)+" --at "+at+" --to "+sh.quote(dest),
		)
	}
	s.steps(
		l.pick("--versions : historique du fichier (dates, tailles, suppression), sans rien écrire.", "--versions: the file's history (dates, sizes, deletion), writes nothing."),
		l.pick("--list --at : ce qui serait restauré tel qu'à cette date, sans rien écrire.", "--list --at: what would be restored as of that date, writes nothing."),
		l.pick("--to : restaure dans un dossier vide (ou absent) hors des sources des jobs. Les fichiers y sont réservés aux administrateurs : les remettre ensuite à leur propriétaire.",
			"--to: restores into an empty (or missing) folder outside the jobs' sources. Files there are reserved to administrators: give them back to their owner afterwards."),
		l.pick("Variante : --at "+at+" --in-place remet à leur place les seuls fichiers absents (ceux qui existent sont laissés).",
			"Alternative: --at "+at+" --in-place puts back only the missing files (existing ones are left alone)."),
	)

	s = proc("date", "Revenir à l'état d'une date (rançongiciel)", "Go back to the state of a date (ransomware)")
	s.warn(l.pick("jamais --in-place sur un poste non nettoyé : restaurer sur un disque vierge, depuis une machine saine (poste réinstallé ou autre machine, voir la procédure suivante).",
		"never --in-place on a computer that has not been cleaned: restore to a blank disk, from a clean machine (reinstalled computer or another machine, see the next procedure)."))
	if keepDays > 0 {
		s.para(fmt.Sprintf(l.pick("Choisir une date antérieure à l'attaque, dans les %d derniers jours.", "Pick a date before the attack, within the last %d days."), keepDays))
	} else {
		s.para(l.pick("Choisir une date antérieure à l'attaque.", "Pick a date before the attack."))
	}
	s.code(l.pick("Tous les jobs, tels qu'à cette date :", "All jobs, as of that date:"),
		agent+" restore --all --list --at "+at,
		agent+" restore --all --at "+at+" --to "+sh.quote(dest),
	)
	s.para(l.pick("Avec --all, chaque job arrive dans un sous-dossier nommé d'après lui. Relancée après une coupure, la même commande reprend là où elle s'est arrêtée.",
		"With --all, each job lands in a sub-folder named after it. Run again after an interruption, the same command resumes where it stopped."))

	s = proc("perdu", "Poste perdu ou remplacé", "Computer lost or replaced")
	cfgNew := sh.newConfig()
	install := l.pick("Installer kura-agent sur la nouvelle machine : zip de la release (kura-agent.exe), à décompresser.",
		"Install kura-agent on the new machine: release zip (kura-agent.exe), to unzip.")
	if !sh.windows {
		install = l.pick("Installer kura-agent sur la nouvelle machine : sudo apt install ./kura-agent_<version>_"+b.Platform.Arch()+".deb (release GitHub).",
			"Install kura-agent on the new machine: sudo apt install ./kura-agent_<version>_"+b.Platform.Arch()+".deb (GitHub release).")
	}
	s.steps(
		install,
		l.pick("Dans la console, page du bucket : télécharger config.yaml (« Configuration du poste ») et créer un paquet « clé seule » (« Clés du poste ») ; copier les deux sur la machine, config.yaml en "+cfgNew+".",
			"In the console, bucket page: download config.yaml (“Configuration du poste”) and create a “key only” package (“Clés du poste”); copy both to the machine, config.yaml as "+cfgNew+"."),
		l.pick("Ranger la clé dans le coffre de la machine (mot de passe du paquet demandé), puis restaurer tous les jobs : commandes ci-dessous.", "Store the key in the machine's vault (the package password is asked), then restore all jobs: commands below."),
		l.pick("Remettre les droits des fichiers restaurés à leurs propriétaires, puis les ramener à leur place.", "Give the restored files back to their owners, then move them back into place."),
		l.pick("Seulement ensuite, réinstaller la sauvegarde planifiée (paquet d'installation complète de la console, kura-agent install --package) : installée sur des dossiers encore vides, elle marquerait les fichiers comme supprimés dans le bucket.",
			"Only then reinstall the scheduled backup (full installation package from the console, kura-agent install --package): installed over still-empty folders, it would mark the files as deleted in the bucket."),
	)
	pack := sh.join(l.pick("<dossier>", "<folder>"), b.Name+"-"+l.pick("AAAAMMJJ", "YYYYMMDD")+".kura")
	na := sh.newAgent()
	s.code(l.pick("Clé et restauration :", "Key and restore:"),
		// import lit ses options avec flag : le fichier vient après elles.
		na+" import --config "+sh.quote(cfgNew)+" --no-test "+sh.quote(pack),
		na+" restore --all --at "+at+" --to "+sh.quote(dest)+" --config "+sh.quote(cfgNew),
	)
	s.para(l.pick("--no-test : la CLI AWS n'est pas encore installée sur une machine neuve ; une clé refusée par Wasabi fait échouer restore aussitôt (code 5), sans rien écrire.",
		"--no-test: the AWS CLI is not installed yet on a new machine; a key refused by Wasabi makes restore fail at once (code 5), writing nothing."))
	if len(regular) > 0 {
		j := regular[0]
		restored := sh.join(dest, j.ID)
		if sh.windows {
			s.code(l.pick("Droits (exemple pour le job ", "Permissions (example for job ")+j.ID+") :",
				`icacls `+sh.quote(restored)+` /setowner `+sh.quote(l.pick("<compte>", "<account>"))+` /T`,
				`icacls `+sh.quote(restored)+` /grant `+sh.quote(l.pick("<compte>", "<account>")+`:(OI)(CI)F`)+` /T`,
			)
		} else {
			s.code(l.pick("Droits (exemple pour le job ", "Permissions (example for job ")+j.ID+") :",
				"sudo chown -R "+l.pick("<compte>:<groupe>", "<account>:<group>")+" "+sh.quote(restored),
			)
		}
	}

	if len(dbs) > 0 {
		s = proc("base", "Remonter une base exportée", "Reload an exported database")
		s.para(l.pick("Restaurer d'abord le fichier de l'export tel qu'à la date voulue, puis le recharger avec l'outil du moteur, en administrateur du serveur de la base.",
			"First restore the export file as of the wanted date, then reload it with the engine's tool, as the database server's administrator."))
		for _, p := range dbs {
			dbExportProcedure(l, sh, cfg, p, s)
		}
	}
	if len(dockers) > 0 {
		s = proc("docker", "Volume Docker", "Docker volume")
		s.para(l.pick("Arrêter les conteneurs qui montent le volume, recréer le volume, y extraire l'archive avec ses propriétaires, relancer.",
			"Stop the containers that mount the volume, recreate the volume, extract the archive into it with its owners, restart."))
		for _, p := range dockers {
			dockerProcedure(l, sh, cfg, p, s)
		}
	}
	if len(encrypted) > 0 {
		s = proc("dechiffrer", "Déchiffrer un fichier restauré", "Decrypt a restored file")
		s.para(l.pick("Un fichier chiffré se restaure tel quel (.age ou .gpg) ; le détenteur de la clé privée le déchiffre ensuite, hors du poste de préférence.",
			"An encrypted file is restored as is (.age or .gpg); the private key holder then decrypts it, preferably away from the computer."))
		var lines []string
		for _, e := range encrypted {
			if e.Type == config.PrepareAge {
				lines = append(lines, "age -d -i "+l.pick("<identite.txt>", "<identity.txt>")+" -o "+l.pick("<fichier>", "<file>")+" "+l.pick("<fichier>", "<file>")+".age")
				break
			}
		}
		for _, e := range encrypted {
			if e.Type == config.PrepareGPG {
				lines = append(lines, "gpg -o "+l.pick("<fichier>", "<file>")+" -d "+l.pick("<fichier>", "<file>")+".gpg")
				break
			}
		}
		s.code("", lines...)
	}

	// 8. Remarques, contacts, dernier test.
	if r := strings.TrimSpace(in.Notes.RestoreNotes); r != "" {
		d.add("remarques", l.pick("Remarques de restauration", "Restore notes")).para(r)
	}
	d.add("contacts", l.pick("Contacts", "Contacts")).table(
		[]string{l.pick("Rôle", "Role"), l.pick("Contact", "Contact")},
		[][]string{
			{l.pick("Éditeur (console kura-ctl)", "Publisher (kura-ctl console)"), orUnknown(l, in.Editor)},
			{l.pick("Contact chez le client", "Client contact"), orUnknown(l, strings.TrimSpace(in.Notes.ContactName+" "+in.Notes.ContactPhone))},
			{l.pick("Détenteur des clés privées", "Private key holder"), orUnknown(l, in.Notes.KeyHolders)},
		})
	d.add("test", l.pick("Dernier test de restauration", "Last restore test")).para(l.pick("Aucun test enregistré.", "No test recorded."))
	return d, nil
}

func regionOr(r string) string {
	if r == "" {
		return "us-east-1"
	}
	return r
}

func orUnknown(l Lang, s string) string {
	if strings.TrimSpace(s) == "" {
		return l.pick("non renseigné", "not provided")
	}
	return strings.TrimSpace(s)
}

func platformLabel(l Lang, p store.Platform) string {
	switch p {
	case store.PlatformLinuxAMD64:
		return "Ubuntu 24.04 / Debian 12 (amd64)"
	case store.PlatformLinuxARM64:
		return "Ubuntu 24.04 / Debian 12 (arm64)"
	}
	return l.pick("Windows (64 bits)", "Windows (64-bit)")
}

var monthsFR = []string{"janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."}

func date(l Lang, t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	t = t.Local()
	if l == EN {
		return t.Format("2 Jan 2006")
	}
	return fmt.Sprintf("%d %s %d", t.Day(), monthsFR[t.Month()-1], t.Year())
}

func dateTime(l Lang, t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return date(l, t) + " " + t.Local().Format("15:04")
}

func jobLabel(j config.Job) string {
	if j.Name != "" && j.Name != j.ID {
		return j.ID + " (" + j.Name + ")"
	}
	return j.ID
}

func excludes(l Lang, ex []string) string {
	if len(ex) == 0 {
		return l.pick("aucune", "none")
	}
	if len(ex) > 3 {
		return strings.Join(ex[:3], ", ") + fmt.Sprintf(l.pick(" (+%d)", " (+%d)"), len(ex)-3)
	}
	return strings.Join(ex, ", ")
}

func schedule(l Lang, s config.Schedule) string {
	switch s.Type {
	case "hourly":
		return l.pick("toutes les heures", "hourly")
	case "weekly":
		return l.pick("chaque semaine (", "weekly (") + strings.Join(s.Days, ", ") + ") " + s.Time
	case "daily":
		return l.pick("chaque jour à ", "daily at ") + s.Time
	}
	return s.Type
}

func keyStatus(l Lang, k store.AccessKey) string {
	switch k.Status {
	case store.KeyIssued:
		return l.pick("remise, installation à confirmer", "issued, installation not confirmed")
	case store.KeyInstalled:
		return l.pick("installée le ", "installed on ") + date(l, k.InstalledAt)
	case store.KeyDeactivated:
		return l.pick("désactivée le ", "deactivated on ") + date(l, k.DeactivatedAt)
	}
	return k.Status
}

// retentionRows : versioning, cycle de vie, Object Lock ; et la durée de conservation
// des anciennes versions (0 : inconnue).
func retentionRows(l Lang, s *wasabi.Settings) ([][]string, int) {
	if s == nil {
		return [][]string{{l.pick("Réglages", "Settings"), l.pick("jamais relevés", "never read")}}, 0
	}
	unread := func(name string) bool {
		_, bad := s.ReadErrors[name]
		_, kept := s.Kept[name]
		return bad && !kept
	}
	var rows [][]string
	v := map[string]string{"Enabled": l.pick("activé", "enabled"), "Suspended": l.pick("suspendu", "suspended")}[s.Versioning]
	if v == "" {
		v = l.pick("désactivé", "disabled")
	}
	if unread("versioning") {
		v = l.pick("illisible au relevé", "unreadable")
	}
	rows = append(rows, []string{"Versioning", v})
	days := 0
	lc := l.pick("aucune règle", "no rule")
	switch {
	case unread("lifecycle"):
		lc = l.pick("illisible au relevé", "unreadable")
	case s.Lifecycle.Present && s.Lifecycle.NoncurrentDays > 0:
		days = s.Lifecycle.NoncurrentDays
		lc = fmt.Sprintf(l.pick("anciennes versions effacées après %d jours", "old versions erased after %d days"), days)
	case s.Lifecycle.Present:
		lc = l.pick("présent, sans expiration des anciennes versions", "present, old versions never expire")
	}
	if s.Lifecycle.ExpiresCurrentDays > 0 {
		lc += fmt.Sprintf(l.pick(" ; versions courantes expirées après %d jours", "; current versions expire after %d days"), s.Lifecycle.ExpiresCurrentDays)
	}
	rows = append(rows, []string{l.pick("Rétention des versions (cycle de vie)", "Version retention (lifecycle)"), lc})
	ol := l.pick("désactivé", "disabled")
	switch {
	case unread("object_lock"):
		ol = l.pick("illisible au relevé", "unreadable")
	case s.ObjectLock.Enabled && s.ObjectLock.Mode != "":
		mode := map[string]string{"GOVERNANCE": l.pick("gouvernance", "governance"), "COMPLIANCE": l.pick("conformité", "compliance")}[s.ObjectLock.Mode]
		ol = fmt.Sprintf(l.pick("activé, mode %s, %d jours", "enabled, %s mode, %d days"), mode, s.ObjectLock.Days)
	case s.ObjectLock.Enabled:
		ol = l.pick("activé, sans rétention par défaut", "enabled, no default retention")
	}
	rows = append(rows, []string{"Object Lock", ol})
	if s.Versioning != "Enabled" {
		days = 0
	}
	return rows, days
}

// regularJobs : jobs qui copient un dossier du poste (pas une préparation).
func regularJobs(cfg *config.Config) []config.Job {
	var out []config.Job
	for _, j := range cfg.Jobs {
		if j.Prepare == "" {
			out = append(out, j)
		}
	}
	return out
}

// sent : préparation que les jobs envoient pour p (elle-même, ou son chiffrement) et
// extension ajoutée par le chiffrement.
func sent(cfg *config.Config, id string) (string, string) {
	if e, ok := cfg.EncrypterOf(id); ok {
		return e.ID, "." + e.Type
	}
	return id, ""
}

func jobOf(cfg *config.Config, prep string) (config.Job, bool) {
	for _, j := range cfg.Jobs {
		if j.Prepare == prep {
			return j, true
		}
	}
	return config.Job{}, false
}

type encryption struct {
	ID, Type   string
	Recipients []string
}

func encryptions(cfg *config.Config) []encryption {
	var out []encryption
	for _, p := range cfg.Prepare {
		if p.Type != config.PrepareAge && p.Type != config.PrepareGPG {
			continue
		}
		e := encryption{ID: p.ID, Type: p.Type}
		for _, r := range cfg.RecipientsOf(p) {
			if p.Type == config.PrepareGPG {
				e.Recipients = append(e.Recipients, groupFP(config.NormalizeFingerprint(r.Fingerprint)))
			} else {
				e.Recipients = append(e.Recipients, strings.TrimSpace(r.Age))
			}
		}
		sort.Strings(e.Recipients)
		out = append(out, e)
	}
	return out
}

func groupFP(fp string) string {
	var parts []string
	for i := 0; i < len(fp); i += 4 {
		parts = append(parts, fp[i:min(i+4, len(fp))])
	}
	return strings.Join(parts, " ")
}

func dbExports(cfg *config.Config) []config.Prepare {
	var out []config.Prepare
	for _, p := range cfg.Prepare {
		if p.Type == config.PrepareDBExport {
			out = append(out, p)
		}
	}
	return out
}

func dockerPreps(cfg *config.Config) []config.Prepare {
	var out []config.Prepare
	for _, p := range cfg.Prepare {
		if p.Type == config.PrepareDocker {
			out = append(out, p)
		}
	}
	return out
}

// dbFiles : fichiers d'un export de base, par base (« <base> » si toutes les bases).
func dbFiles(p config.Prepare) []string {
	bases := p.Databases
	if len(bases) == 0 {
		bases = []string{"<base>"}
	}
	var out []string
	for _, db := range bases {
		switch p.Engine {
		case config.EnginePostgreSQL:
			out = append(out, db+".dump")
		case config.EngineMySQL:
			out = append(out, db+".sql.gz")
		case config.EngineSQLServer:
			out = append(out, db+".bak")
		}
	}
	if p.Engine == config.EnginePostgreSQL {
		out = append(out, "globals.sql")
	}
	return out
}

// preparations : une ligne par préparation : contenu, job qui l'envoie, fichiers.
func preparations(l Lang, sh shell, cfg *config.Config) [][]string {
	var rows [][]string
	for _, p := range cfg.Prepare {
		sid, ext := sent(cfg, p.ID)
		by := l.pick("aucun job", "no job")
		if j, ok := jobOf(cfg, sid); ok {
			by = jobLabel(j) + " → " + j.Destination + "/"
		}
		var content, files string
		switch p.Type {
		case config.PrepareZip:
			content = l.pick("archive zip de ", "zip archive of ") + sh.path(p.Source)
			files = p.ID + ".zip" + ext
		case config.PrepareDBExport:
			content = l.pick("export ", "export ") + engineLabel(p.Engine)
			if len(p.Databases) > 0 {
				content += l.pick(" des bases ", " of databases ") + strings.Join(p.Databases, ", ")
			} else {
				content += l.pick(", toutes les bases sauf système", ", all non-system databases")
			}
			fs := dbFiles(p)
			for i := range fs {
				fs[i] += ext
			}
			files = strings.Join(fs, ", ")
		case config.PrepareDocker:
			content = l.pick("volumes Docker ", "Docker volumes ") + strings.Join(p.Volumes, ", ")
			var fs []string
			for _, v := range p.Volumes {
				fs = append(fs, v+".tar.gz"+ext)
			}
			files = strings.Join(fs, ", ")
		case config.PrepareAge, config.PrepareGPG:
			if p.Input != "" {
				content = l.pick("chiffrement ", "encryption ") + p.Type + l.pick(" de la préparation ", " of preparation ") + p.Input
				files = l.pick("ceux de ", "those of ") + p.Input + l.pick(", suivis de .", ", followed by .") + p.Type
			} else {
				content = l.pick("chiffrement ", "encryption ") + p.Type + l.pick(" de ", " of ") + sh.path(p.Source)
				files = l.pick("chaque fichier sous son nom suivi de .", "each file under its name followed by .") + p.Type
			}
			if p.Input != "" {
				by = l.pick("voir ", "see ") + p.Input
				if j, ok := jobOf(cfg, p.ID); ok {
					by = jobLabel(j) + " → " + j.Destination + "/"
				}
			}
		default:
			content = p.Type
		}
		rows = append(rows, []string{p.ID + " (" + p.Type + ")", content, by, files})
	}
	return rows
}

func engineLabel(e string) string {
	switch e {
	case config.EnginePostgreSQL:
		return "PostgreSQL"
	case config.EngineMySQL:
		return "MySQL / MariaDB"
	case config.EngineSQLServer:
		return "SQL Server"
	}
	return e
}

// toolDir : dossier d'un outil déclaré (pg_restore est à côté de pg_dump).
func toolDir(sh shell, tool string) string {
	if tool == "" {
		return ""
	}
	if sh.windows {
		p := sh.path(tool)
		if i := strings.LastIndex(p, `\`); i >= 0 {
			return p[:i]
		}
		return ""
	}
	return path.Dir(tool)
}

func dbExportProcedure(l Lang, sh shell, cfg *config.Config, p config.Prepare, s section) {
	sid, ext := sent(cfg, p.ID)
	// Le dossier de la préparation se restaure en une fois, dans un dossier à lui (--to
	// demande un dossier absent ou vide) : il y arrive sous son nom.
	to, at := sh.join(sh.restoreDir(l), p.ID), dateHolder(l)
	dest := sh.join(to, sid)
	s.code(p.ID+" · "+engineLabel(p.Engine)+l.pick(" : restaurer l'export ("+strings.Join(withExt(dbFiles(p), ext), ", ")+")", ": restore the export ("+strings.Join(withExt(dbFiles(p), ext), ", ")+")"),
		sh.agent()+" restore "+sh.quote(sh.staging(sid))+" --at "+at+" --to "+sh.quote(to))
	if ext != "" {
		s.para(l.pick("Export chiffré : déchiffrer d'abord chaque fichier dans ce dossier (procédure « Déchiffrer un fichier restauré »).",
			"Encrypted export: first decrypt each file in that folder (procedure “Decrypt a restored file”)."))
	}
	db := "<base>"
	if len(p.Databases) > 0 {
		db = p.Databases[0]
	}
	in := func(f string) string { return sh.quote(sh.join(dest, f)) }
	bin := func(tool, def string) string {
		if dir := toolDir(sh, tool); dir != "" {
			return sh.quote(sh.join(dir, def))
		}
		return def
	}
	switch p.Engine {
	case config.EnginePostgreSQL:
		psql, pgRestore := bin(cfg.Tools.PgDump, exe(sh, "psql")), bin(cfg.Tools.PgDump, exe(sh, "pg_restore"))
		s.code(l.pick("Recharger (serveur neuf : rôles d'abord, avec globals.sql) :", "Reload (new server: roles first, with globals.sql):"),
			psql+" -U postgres -f "+in("globals.sql"),
			pgRestore+" -U postgres --create -d postgres "+in(db+".dump"),
		)
		s.para(l.pick("Base existante : --clean --if-exists -d "+db+" à la place de --create -d postgres (la base actuelle est remplacée).",
			"Existing database: --clean --if-exists -d "+db+" instead of --create -d postgres (the current database is replaced)."))
	case config.EngineMySQL:
		mysql := bin(cfg.Tools.MySQLDump, exe(sh, "mysql"))
		var unzip string
		if sh.windows {
			unzip = `"C:\Program Files\7-Zip\7z.exe" e ` + in(db+".sql.gz") + " -o" + sh.quote(dest)
		} else {
			unzip = "gunzip -k " + in(db+".sql.gz")
		}
		s.code(l.pick("Recharger :", "Reload:"),
			unzip,
			mysql+" -u root -p -e "+sh.quote("CREATE DATABASE IF NOT EXISTS `"+db+"`"),
			mysql+" -u root -p "+db+" < "+in(db+".sql"),
		)
	case config.EngineSQLServer:
		inst := p.Instance
		if inst == "" {
			inst = "localhost"
		}
		sqlcmd := bin(cfg.Tools.SQLCmd, "sqlcmd.exe")
		s.code(l.pick("Recharger (RESTORE DATABASE, en administrateur de l'instance) :", "Reload (RESTORE DATABASE, as the instance administrator):"),
			sqlcmd+" -S "+sh.quote(inst)+" -E -Q "+sh.quote("RESTORE DATABASE ["+strings.ReplaceAll(db, "]", "]]")+"] FROM DISK = N'"+
				strings.ReplaceAll(sh.join(dest, db+".bak"), "'", "''")+"' WITH RECOVERY"),
		)
		s.para(l.pick("Base existante : ajouter , REPLACE (la base actuelle est écrasée) ; sur un autre serveur, MOVE pour placer les fichiers de données.",
			"Existing database: add , REPLACE (the current database is overwritten); on another server, MOVE to place the data files."))
	}
}

func exe(sh shell, name string) string {
	if sh.windows {
		return name + ".exe"
	}
	return name
}

func dockerProcedure(l Lang, sh shell, cfg *config.Config, p config.Prepare, s section) {
	sid, ext := sent(cfg, p.ID)
	to, at := sh.join(sh.restoreDir(l), p.ID), dateHolder(l)
	dest := sh.join(to, sid)
	lines := []string{sh.agent() + " restore " + sh.quote(sh.staging(sid)) + " --at " + at + " --to " + sh.quote(to)}
	if ext != "" {
		lines = append(lines, l.pick("# déchiffrer chaque archive dans ", "# decrypt each archive in ")+dest+l.pick(" (procédure « Déchiffrer »)", " (procedure “Decrypt”)"))
	}
	lines = append(lines, "docker compose stop")
	for _, v := range p.Volumes {
		lines = append(lines,
			"docker volume rm "+v+" && docker volume create "+v,
			"docker run --rm -v "+v+":/v -v "+dest+":/b:ro alpine tar -xzpf /b/"+v+".tar.gz --numeric-owner -C /v",
		)
	}
	lines = append(lines, "docker compose start")
	s.code(p.ID+" · "+strings.Join(p.Volumes, ", "), lines...)
}

func withExt(files []string, ext string) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f + ext
	}
	return out
}

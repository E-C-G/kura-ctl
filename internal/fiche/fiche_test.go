package fiche

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/store"
	"github.com/E-C-G/kura-ctl/internal/wasabi"
)

var now = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

const gpgKey = `        key: |
          -----BEGIN PGP PUBLIC KEY BLOCK-----

          mDMEZx+…
          -----END PGP PUBLIC KEY BLOCK-----
`

// windowsConfig : modèle Windows, plus un export PostgreSQL chiffré par age, une
// archive chiffrée par gpg et un export SQL Server.
func windowsConfig(b store.Bucket, age string) string {
	return strings.Replace(poste.TemplateFor(b, store.PlatformWindows), "\njobs:\n", `
tools:
  zip: "C:/Program Files/7-Zip/7z.exe"
  pg_dump: "C:/Program Files/PostgreSQL/17/bin/pg_dump.exe"
  sqlcmd: "C:/Program Files/SqlCmd/sqlcmd.exe"
  gpg: "C:/Program Files (x86)/GnuPG/bin/gpg.exe"
encryption:
  age:
    recipients:
      - `+age+`
prepare:
  - id: compta-db
    type: db_export
    engine: postgresql
    user: kura_backup
    password: credential:compta-db
    databases: [compta]
  - id: compta-chiffre
    type: age
    input: compta-db
  - id: courrier
    type: zip
    source: "${PROFILE:alice}/Courrier"
  - id: courrier-chiffre
    type: gpg
    input: courrier
    recipients:
      - fingerprint: 0123456789ABCDEF0123456789ABCDEF01234567
`+gpgKey+`  - id: gestion-db
    type: db_export
    engine: sqlserver
    instance: 'localhost\SQLEXPRESS'
    databases: [Gestion]

jobs:
  - id: compta
    source: "${STAGING:compta-chiffre}"
    destination: BASES/COMPTA
  - id: courrier
    source: "${STAGING:courrier-chiffre}"
    destination: COURRIER
  - id: gestion
    source: "${STAGING:gestion-db}"
    destination: BASES/GESTION
  - id: profil
    source: "${PROFILE:alice}/Documents"
    destination: PROFILS/alice
`, 1)
}

// linuxConfig : modèle Linux, plus un export MySQL et des volumes Docker.
func linuxConfig(b store.Bucket) string {
	return strings.Replace(poste.TemplateFor(b, store.PlatformLinuxAMD64), "\njobs:\n", `
tools:
  mysqldump: /usr/bin/mariadb-dump
prepare:
  - id: site-db
    type: db_export
    engine: mysql
    socket: /run/mysqld/mysqld.sock
    databases: [site]
  - id: appli
    type: docker_volume
    volumes: [appli_db, appli_uploads]

jobs:
  - id: site
    source: "${STAGING:site-db}"
    destination: BASES/SITE
  - id: appli
    source: "${STAGING:appli}"
    destination: DOCKER/APPLI
  - id: web
    name: Site web
    source: "/srv/www/mon site"
    destination: WEB
`, 1)
}

func input(t *testing.T, p store.Platform, text string) Input {
	t.Helper()
	b := store.Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme", Poste: "SRV01", Platform: p}
	c, err := poste.CheckFor(text, b, p)
	if err != nil {
		t.Fatal(err)
	}
	sha := poste.TextSHA256(text)
	return Input{
		Bucket: b, ClientName: "ACME", Checked: c, Now: now, Lang: FR, AccountID: "100000000042",
		Config: store.PosteConfig{Bucket: b.Name, YAML: text, UpdatedAt: now.Add(-time.Hour), PosteSHA: sha, PosteAt: now.Add(-time.Hour)},
		Settings: &wasabi.Settings{Versioning: "Enabled", ReadAt: now.Add(-2 * time.Hour),
			ObjectLock: wasabi.ObjectLock{Enabled: true, Mode: "GOVERNANCE", Days: 30},
			Lifecycle:  wasabi.Lifecycle{Present: true, NoncurrentDays: 90}},
		Keys: []store.AccessKey{{ID: "AKIDPOSTE0001", Status: store.KeyInstalled, CredentialName: "wasabi", CreatedAt: now.AddDate(0, -1, 0)},
			{ID: "AKIDPOSTE0000", Status: store.KeyDeleted, CredentialName: "wasabi"}},
		Notes:  store.PosteNotes{ContactName: "Alice Martin", ContactPhone: "01 23 45 67 89", KeyHolders: "Alice Martin, Bob Durand", KeyLocations: "coffre du bureau ; coffre bancaire"},
		Editor: "E-C-G, 04 00 00 00 00",
	}
}

func newAgeKey(t *testing.T) *age.X25519Identity {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func text(d Doc) string { return d.Markdown() }

func TestWindowsSheet(t *testing.T) {
	id := newAgeKey(t)
	in := input(t, store.PlatformWindows, windowsConfig(store.Bucket{Name: "acme-srv01", Region: "eu-central-1", Poste: "SRV01"}, id.Recipient().String()))
	d, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	md := strings.ReplaceAll(text(d), `\\`, `\`)
	for _, want := range []string{
		"Fiche de restauration · SRV01", "ACME (acme)", "https://s3.eu-central-1.wasabisys.com", "100000000042",
		"anciennes versions effacées après 90 jours", "activé, mode gouvernance, 30 jours", "récupérable 90 jours",
		"DATA/", "BASES/COMPTA/", "PROFILS/alice/", `D:\Donnees`, "chaque jour à 22:30",
		`compta.dump.age`, "globals.sql.age", "courrier.zip.gpg", "Gestion.bak",
		"AKIDPOSTE0001", "credential:wasabi", id.Recipient().String(), "0123 4567 89AB CDEF",
		"Alice Martin, Bob Durand", "coffre du bureau", "E-C-G, 04 00 00 00 00", "compta-db (credential:compta-db)",
		`"C:\Program Files\Kura\kura-agent.exe" restore "D:\Donnees\<dossier>\<fichier>" --versions`,
		`"C:\Program Files\Kura\kura-agent.exe" restore --all --at AAAA-MM-JJ --to "E:\Restauration"`,
		`"C:\Program Files\Kura\kura-agent.exe" restore "C:\ProgramData\Kura\staging\compta-chiffre" --at AAAA-MM-JJ --to "E:\Restauration\compta-db"`,
		`kura-agent.exe import --config "C:\Kura\config.yaml" --no-test "<dossier>\acme-srv01-AAAAMMJJ.kura"`,
		`"C:\Program Files\PostgreSQL\17\bin\pg_restore.exe" -U postgres --create -d postgres "E:\Restauration\compta-db\compta-chiffre\compta.dump"`,
		`"C:\Program Files\SqlCmd\sqlcmd.exe" -S "localhost\SQLEXPRESS" -E -Q "RESTORE DATABASE [Gestion] FROM DISK = N'E:\Restauration\gestion-db\gestion-db\Gestion.bak' WITH RECOVERY"`,
		"icacls", "jamais --in-place", "Procédure 5 · Déchiffrer", "age -d -i", "gpg -o",
		"Aucun test enregistré.",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("fiche Windows sans %q", want)
		}
	}
	for _, not := range []string{"docker", "Volume Docker", "sudo", "AKIDPOSTE0000", "hc-url\n"} {
		if strings.Contains(md, not) {
			t.Errorf("fiche Windows avec %q", not)
		}
	}
	if len(d.Banners) != 0 {
		t.Errorf("bandeaux inattendus : %v", d.Banners)
	}
}

func TestLinuxSheet(t *testing.T) {
	in := input(t, store.PlatformLinuxAMD64, linuxConfig(store.Bucket{Name: "acme-srv01", Region: "eu-central-1", Poste: "SRV01"}))
	d, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	md := strings.NewReplacer(`\_`, `_`, "&lt;", "<", "&gt;", ">").Replace(text(d))
	for _, want := range []string{
		"Ubuntu 24.04 / Debian 12 (amd64)", "/home/utilisateur/Documents",
		"sudo kura-agent restore '/home/utilisateur/Documents/<dossier>/<fichier>' --versions",
		"sudo kura-agent restore '/srv/www/mon site/<dossier>' --list --at AAAA-MM-JJ",
		"sudo kura-agent restore /var/lib/kura/staging/site-db --at AAAA-MM-JJ --to /mnt/restauration/site-db",
		"sudo kura-agent restore /var/lib/kura/staging/appli --at AAAA-MM-JJ --to /mnt/restauration/appli",
		"-v /mnt/restauration/appli/appli:/b:ro alpine tar -xzpf /b/appli_uploads.tar.gz",
		"docker volume rm appli_db && docker volume create appli_db",
		"/usr/bin/mysql -u root -p site < /mnt/restauration/site-db/site-db/site.sql", "gunzip -k",
		"sudo apt install ./kura-agent_<version>_amd64.deb", "sudo chown -R",
		"Procédure 5 · Volume Docker",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("fiche Linux sans %q", want)
		}
	}
	for _, not := range []string{"Déchiffrer", "age -d", "gpg", "icacls", `C:\`, "Clés privées du chiffrement"} {
		if strings.Contains(md, not) {
			t.Errorf("fiche Linux avec %q", not)
		}
	}
}

// Seules les procédures utiles : un poste sans préparation n'a ni base, ni Docker,
// ni déchiffrement.
func TestOnlyUsefulProcedures(t *testing.T) {
	b := store.Bucket{Name: "acme-srv01", Region: "eu-central-1", Poste: "SRV01"}
	in := input(t, store.PlatformWindows, poste.TemplateFor(b, store.PlatformWindows))
	d, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, s := range d.Sections {
		if strings.HasPrefix(s.Title, "Procédure") {
			titles = append(titles, s.Title)
		}
	}
	want := []string{"Procédure 1 · Retrouver un fichier ou un dossier supprimé", "Procédure 2 · Revenir à l'état d'une date (rançongiciel)", "Procédure 3 · Poste perdu ou remplacé"}
	if strings.Join(titles, "|") != strings.Join(want, "|") {
		t.Fatalf("procédures : %v", titles)
	}
	if md := text(d); strings.Contains(md, "Préparations") || strings.Contains(md, "clé privée age ou gpg du client") {
		t.Fatal("préparations ou clé privée sans chiffrement")
	}
}

func TestEnglishSheet(t *testing.T) {
	in := input(t, store.PlatformWindows, windowsConfig(store.Bucket{Name: "acme-srv01", Region: "eu-central-1", Poste: "SRV01"}, newAgeKey(t).Recipient().String()))
	fr, _ := Build(in)
	in.Lang = EN
	en, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	md := strings.ReplaceAll(text(en), `\\`, `\`)
	for _, want := range []string{"Restore sheet · SRV01", "Where the backups are", "Procedure 1 · Recover a deleted file or folder",
		`--to "E:\Restore"`, "--at YYYY-MM-DD", "No test recorded."} {
		if !strings.Contains(md, want) {
			t.Errorf("fiche anglaise sans %q", want)
		}
	}
	if strings.Contains(md, "Procédure") || strings.Contains(md, "jamais relevés") {
		t.Error("français dans la fiche anglaise")
	}
	if fr.Fingerprint != en.Fingerprint {
		t.Error("l'empreinte dépend de la langue")
	}
}

func TestBannersAndBlocked(t *testing.T) {
	text := windowsConfig(store.Bucket{Name: "acme-srv01", Region: "eu-central-1", Poste: "SRV01"}, newAgeKey(t).Recipient().String())
	in := input(t, store.PlatformWindows, text)
	in.Config.PosteSHA = strings.Repeat("0", 64)
	in.Settings = nil
	d, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(d.Banners, "\n")
	if !strings.Contains(all, "Configuration du poste modifiée depuis, importer la configuration avant d'imprimer.") && !strings.Contains(all, "configuration du poste modifiée depuis, importer la configuration avant d'imprimer.") {
		t.Errorf("bandeau de configuration périmée absent : %v", d.Banners)
	}
	if !strings.Contains(all, "jamais relevés") {
		t.Errorf("bandeau des réglages absent : %v", d.Banners)
	}
	in.Config.PosteSHA = ""
	if d, _ := Build(in); !strings.Contains(strings.Join(d.Banners, "\n"), "inconnue de la console") {
		t.Errorf("poste inconnu non signalé : %v", d.Banners)
	}
	if _, err := Build(Input{Bucket: in.Bucket}); err != ErrNoConfig {
		t.Fatalf("poste sans configuration : %v", err)
	}
	if _, err := Consigne(Input{Bucket: in.Bucket}); err != ErrNoConfig {
		t.Fatalf("consigne sans configuration : %v", err)
	}
}

func TestFingerprintFollowsDescribedState(t *testing.T) {
	in := input(t, store.PlatformWindows, poste.TemplateFor(store.Bucket{Name: "acme-srv01", Region: "eu-central-1"}, store.PlatformWindows))
	base := Fingerprint(in)
	later := in
	later.Now = now.Add(48 * time.Hour)
	later.Settings = &wasabi.Settings{Versioning: "Enabled", ReadAt: now.Add(24 * time.Hour), ObjectLock: in.Settings.ObjectLock, Lifecycle: in.Settings.Lifecycle}
	if Fingerprint(later) != base {
		t.Fatal("empreinte changée par la date seule")
	}
	changes := map[string]func(*Input){
		"configuration": func(i *Input) { i.Config.YAML += "# modifiée\n" },
		"cycle de vie":  func(i *Input) { s := *i.Settings; s.Lifecycle.NoncurrentDays = 30; i.Settings = &s },
		"clé tournée": func(i *Input) {
			i.Keys = append([]store.AccessKey{{ID: "AKIDPOSTE0002", Status: store.KeyIssued}}, i.Keys...)
		},
		"champs": func(i *Input) { i.Notes.KeyLocations = "ailleurs" },
	}
	for name, f := range changes {
		c := in
		f(&c)
		if Fingerprint(c) == base {
			t.Errorf("%s : empreinte inchangée", name)
		}
	}
}

func TestConsigneAndWitness(t *testing.T) {
	id := newAgeKey(t)
	in := input(t, store.PlatformWindows, windowsConfig(store.Bucket{Name: "acme-srv01", Region: "eu-central-1", Poste: "SRV01"}, id.Recipient().String()))
	d, err := Consigne(in)
	if err != nil {
		t.Fatal(err)
	}
	md := text(d)
	for _, want := range []string{"Consigne de garde des clés privées · SRV01", id.Recipient().String(), "0123 4567 89AB CDEF 0123 4567 89AB CDEF 0123 4567",
		"Deux copies, deux supports, deux lieux.", "Jamais sur le poste sauvegardé", "Deux détenteurs nommés", "Contrôle une fois par an",
		"Perte d'une clé", "Départ d'un détenteur", "kura-temoin.age", "Accusé de réception", "Alice Martin, Bob Durand",
		"gpg --clearsign --local-user 0123456789ABCDEF0123456789ABCDEF01234567"} {
		if !strings.Contains(strings.ReplaceAll(md, `\-`, "-"), want) {
			t.Errorf("consigne sans %q", want)
		}
	}
	name, data, err := Witness(in.Checked.Config, 1)
	if err != nil || name != "kura-temoin.age" {
		t.Fatalf("témoin : %s %v", name, err)
	}
	r, err := age.Decrypt(bytes.NewReader(data), id)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	if string(got) != WitnessText {
		t.Fatalf("témoin : %q", got)
	}
	if _, err := age.Decrypt(bytes.NewReader(data), newAgeKey(t)); err == nil {
		t.Fatal("témoin lisible par une autre clé")
	}
	if _, _, err := Witness(in.Checked.Config, 2); err == nil {
		t.Fatal("témoin d'une clé absente")
	}
	plain := input(t, store.PlatformWindows, poste.TemplateFor(in.Bucket, store.PlatformWindows))
	if _, err := Consigne(plain); err != ErrNoEncryption {
		t.Fatalf("consigne sans chiffrement : %v", err)
	}
}

// Aucun secret connu de la console ou du paquet dans la fiche ou la consigne.
func TestNoSecretInDocuments(t *testing.T) {
	id := newAgeKey(t)
	in := input(t, store.PlatformWindows, windowsConfig(store.Bucket{Name: "acme-srv01", Region: "eu-central-1", Poste: "SRV01"}, id.Recipient().String()))
	fiche, _ := Build(in)
	consigne, _ := Consigne(in)
	for _, d := range []Doc{fiche, consigne} {
		md := d.Markdown()
		for _, secret := range []string{id.String(), "AGE-SECRET-KEY-1", "PRIVATE KEY", "PUBLIC KEY BLOCK", "hc-ping.com"} {
			if strings.Contains(md, secret) {
				t.Errorf("%s contient %q", d.Title, secret)
			}
		}
	}
}

func TestCheckNote(t *testing.T) {
	ok := []string{"", "Alice Martin, 06 12 34 56 78", "coffre du bureau et coffre bancaire (agence Lyon Part-Dieu)",
		"/home/utilisateur/Documents/Comptabilite/Archives/2026", "Réinstaller Sage avant de remonter la base ; mot de passe chez le dirigeant",
		"https://wiki.example.com/acme/restauration", "/srv/Partage/Comptabilite/Exercice2024/Clients/Factures2025"}
	for _, s := range ok {
		if err := CheckNote("champ", s); err != nil {
			t.Errorf("%q refusé : %v", s, err)
		}
	}
	bad := map[string]string{
		"AGE-SECRET-KEY-1QYQSZQGPQYQSZQGPQYQSZQGPQYQSZQGPQYQSZQGPQYQSZQGPQYQS": "clé privée age",
		"-----BEGIN PGP PRIVATE KEY BLOCK-----":                                "clé privée",
		"clé AKIAIOSFODNN7EXAMPLE":                                             "clé d'accès",
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY":                             "clé secrète",
		"mot de passe : Soleil2026!":                                           "mot de passe",
		"password=hunter2":                                                     "mot de passe",
		"paquet K7QM-2XRT-9HWB-P4NC-VJ3F":                                      "paquet",
		"https://hc-ping.com/0f2a":                                             "ping",
		"clewasabiwJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY":                    "clé secrète collée à un mot",
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEYx":                            "clé secrète suivie d'une lettre",
	}
	for s, why := range bad {
		if err := CheckNote("champ", s); err == nil {
			t.Errorf("%s accepté : %q", why, s)
		}
	}
	if err := CheckNote("champ", strings.Repeat("a", MaxNote+1)); err == nil {
		t.Error("champ trop long accepté")
	}
}

func TestMarkdownEscapes(t *testing.T) {
	d := Doc{Lang: FR, Title: "T", Sections: []Section{{Title: "S", Blocks: []Block{
		{Kind: Para, Text: "<script>alert(1)</script> *gras* [lien](x)"},
		{Kind: Table, Head: []string{"a"}, Rows: [][]string{{"x | y"}}},
		{Kind: Code, Lines: []string{"echo ```"}},
	}}}}
	md := d.Markdown()
	for _, not := range []string{"<script>", "*gras*", "[lien]"} {
		if strings.Contains(md, not) {
			t.Errorf("Markdown non échappé : %q", not)
		}
	}
	if !strings.Contains(md, `x \| y`) || !strings.Contains(md, "````\necho ```\n````") {
		t.Errorf("Markdown :\n%s", md)
	}
}

// TestConsigneFingerprint : la consigne passe « à remettre » quand un destinataire age
// ou gpg change, ou ses détenteurs ; pas pour un job ou un réglage du bucket.
func TestConsigneFingerprint(t *testing.T) {
	b := store.Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme", Poste: "SRV01", Platform: store.PlatformWindows}
	first := newAgeKey(t).Recipient().String()
	text := windowsConfig(b, first)
	in := input(t, store.PlatformWindows, text)
	base := ConsigneFingerprint(in)
	if d, err := Consigne(in); err != nil || d.Fingerprint != base {
		t.Fatalf("empreinte de la consigne : %v", err)
	}
	same := input(t, store.PlatformWindows, strings.Replace(text, "  - id: profil\n", "  - id: autre\n    source: \"D:/Autre\"\n    destination: AUTRE\n  - id: profil\n", 1))
	same.Settings = nil
	if ConsigneFingerprint(same) != base {
		t.Error("empreinte changée par un job ou les réglages")
	}
	other := input(t, store.PlatformWindows, windowsConfig(b, newAgeKey(t).Recipient().String()))
	if ConsigneFingerprint(other) == base {
		t.Error("nouveau destinataire age : empreinte inchangée")
	}
	moved := in
	moved.Notes.KeyLocations = "ailleurs"
	if ConsigneFingerprint(moved) == base {
		t.Error("lieux des copies : empreinte inchangée")
	}
}

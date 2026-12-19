package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "kura-ctl.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestMigrationsAreIdempotent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "k.db")
	for i := 0; i < 2; i++ {
		s, err := Open(p)
		if err != nil {
			t.Fatalf("ouverture %d : %v", i, err)
		}
		s.Close()
	}
}

func TestAuditIsAppendOnly(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if err := s.Audit(ctx, "import", "acme-srv01", ResultOK, "client acme"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE audit SET result = 'x'`); err == nil {
		t.Fatal("modification du journal acceptée")
	}
	if _, err := s.db.Exec(`DELETE FROM audit`); err == nil {
		t.Fatal("suppression dans le journal acceptée")
	}
	log, err := s.AuditLog(ctx, 10)
	if err != nil || len(log) != 1 || log[0].Action != "import" || log[0].Who == "" {
		t.Fatalf("journal : %+v %v", log, err)
	}
}

func TestBucketsAndUsage(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if err := s.ImportBucket(ctx, Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme"}); err == nil {
		t.Fatal("bucket importé pour un client inexistant")
	}
	if err := s.EnsureClient(ctx, Client{Code: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureClient(ctx, Client{Code: "acme", Name: "Autre nom"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ImportBucket(ctx, Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme", Poste: "SRV01"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ImportBucket(ctx, Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme"}); err == nil {
		t.Fatal("double import accepté")
	}
	if _, err := s.Bucket(ctx, "absent"); err != ErrNotFound {
		t.Fatalf("bucket absent : %v", err)
	}
	if err := s.SaveBucketAudit(ctx, "acme-srv01", `{"versioning":"Enabled"}`, `[]`, ""); err != nil {
		t.Fatal(err)
	}
	b, err := s.Bucket(ctx, "acme-srv01")
	if err != nil || b.Poste != "SRV01" || b.AuditedAt.IsZero() || b.SettingsJSON == "" {
		t.Fatalf("bucket : %+v %v", b, err)
	}

	if d, _ := s.LastUsageDay(ctx, "acme-srv01"); d != "" {
		t.Fatalf("aucun usage attendu, reçu %q", d)
	}
	rows := []Usage{
		{Bucket: "acme-srv01", Day: "2026-10-24", ActiveBytes: 100, PaddedBytes: 110, Objects: 3},
		{Bucket: "acme-srv01", Day: "2026-10-25", ActiveBytes: 120, PaddedBytes: 130, Objects: 4},
	}
	if err := s.UpsertUsage(ctx, rows); err != nil {
		t.Fatal(err)
	}
	rows[1].ActiveBytes = 125 // la journée est recalculée par Wasabi : remplacée
	if err := s.UpsertUsage(ctx, rows[1:]); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.LastUsageDay(ctx, "acme-srv01"); d != "2026-10-25" {
		t.Fatalf("dernier jour %q", d)
	}
	got, err := s.UsageRange(ctx, "acme-srv01", "2026-10-01", "2026-10-31")
	if err != nil || len(got) != 2 || got[1].ActiveBytes != 125 {
		t.Fatalf("usage : %+v %v", got, err)
	}
	if err := s.UpsertUsage(ctx, []Usage{{Bucket: "inconnu", Day: "2026-10-25"}}); err == nil {
		t.Fatal("usage d'un bucket non importé accepté")
	}
}

func TestSettings(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if v, _ := s.Setting(ctx, "price_per_tb", "6.99"); v != "6.99" {
		t.Fatalf("défaut : %q", v)
	}
	s.SetSetting(ctx, "price_per_tb", "7.50")
	s.SetSetting(ctx, "price_per_tb", "8")
	if v, _ := s.Setting(ctx, "price_per_tb", "6.99"); v != "8" {
		t.Fatalf("réglage : %q", v)
	}
	_ = time.Now
}

func TestAccessKeys(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	st.EnsureClient(ctx, Client{Code: "acme", Name: "Acme"})
	st.ImportBucket(ctx, Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme"})
	if err := st.AddKey(ctx, AccessKey{ID: "AKID1", UserName: "kura-acme-srv01", Bucket: "acme-srv01", CredentialName: "wasabi"}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddKey(ctx, AccessKey{ID: "AKID2", UserName: "kura-acme-srv01", Bucket: "inconnu", CredentialName: "wasabi"}); err == nil {
		t.Fatal("clé d'un bucket inconnu acceptée")
	}
	st.MarkKeyDownloaded(ctx, "AKID1")
	st.SetKeyStatus(ctx, "AKID1", KeyInstalled)
	st.SetKeyStatus(ctx, "AKID1", KeyDeactivated)
	k, err := st.Key(ctx, "AKID1")
	if err != nil || k.Status != KeyDeactivated || k.DownloadedAt.IsZero() || k.InstalledAt.IsZero() || k.DeactivatedAt.IsZero() {
		t.Fatalf("clé : %+v %v", k, err)
	}
	st.SetKeyStatus(ctx, "AKID1", KeyInstalled) // réactivée
	if k, _ = st.Key(ctx, "AKID1"); !k.DeactivatedAt.IsZero() {
		t.Fatal("date de désactivation conservée après réactivation")
	}
	if err := st.SetKeyStatus(ctx, "AKIDX", KeyInstalled); err != ErrNotFound {
		t.Fatalf("clé inconnue : %v", err)
	}
}

func TestPosteConfig(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	st.EnsureClient(ctx, Client{Code: "acme", Name: "Acme"})
	st.ImportBucket(ctx, Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme"})
	if _, err := st.PosteConfig(ctx, "acme-srv01"); err != ErrNotFound {
		t.Fatalf("aucune configuration : %v", err)
	}
	if b, _ := st.Bucket(ctx, "acme-srv01"); b.Platform != PlatformWindows {
		t.Fatalf("système par défaut : %q", b.Platform)
	}
	for _, c := range []struct {
		yaml string
		p    Platform
	}{{"version: 1\n", PlatformWindows}, {"version: 1\n# v2\n", PlatformLinuxARM64}} {
		if err := st.SavePosteConfig(ctx, "acme-srv01", c.p, c.yaml); err != nil {
			t.Fatal(err)
		}
		pc, err := st.PosteConfig(ctx, "acme-srv01")
		if err != nil || pc.YAML != c.yaml || pc.UpdatedAt.IsZero() {
			t.Fatalf("%+v %v", pc, err)
		}
		if b, _ := st.Bucket(ctx, "acme-srv01"); b.Platform != c.p {
			t.Fatalf("système %q, attendu %q", b.Platform, c.p)
		}
	}
	if err := st.SavePosteConfig(ctx, "inconnu", PlatformWindows, "version: 1\n"); err == nil {
		t.Fatal("configuration d'un bucket inconnu acceptée")
	}
	if err := st.SavePosteConfig(ctx, "acme-srv01", "macos", "version: 1\n"); err == nil {
		t.Fatal("système inconnu accepté")
	}
	if pc, _ := st.PosteConfig(ctx, "acme-srv01"); pc.YAML != "version: 1\n# v2\n" {
		t.Fatalf("configuration remplacée malgré le refus : %q", pc.YAML)
	}
}

func TestPosteSHA(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	st.EnsureClient(ctx, Client{Code: "acme", Name: "Acme"})
	st.ImportBucket(ctx, Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme"})
	if err := st.SetPosteSHA(ctx, "acme-srv01", "ab"); err != ErrNotFound {
		t.Fatalf("sans configuration : %v", err)
	}
	if err := st.SavePosteConfig(ctx, "acme-srv01", PlatformWindows, "version: 1\n"); err != nil {
		t.Fatal(err)
	}
	if pc, _ := st.PosteConfig(ctx, "acme-srv01"); pc.PosteSHA != "" || !pc.PosteAt.IsZero() {
		t.Fatalf("poste inconnu attendu : %+v", pc)
	}
	if err := st.ImportPosteConfig(ctx, "acme-srv01", PlatformLinuxAMD64, "version: 1\n# poste\n", "ab12"); err != nil {
		t.Fatal(err)
	}
	pc, err := st.PosteConfig(ctx, "acme-srv01")
	if err != nil || pc.YAML != "version: 1\n# poste\n" || pc.PosteSHA != "ab12" || pc.PosteAt.IsZero() {
		t.Fatalf("%+v %v", pc, err)
	}
	if b, _ := st.Bucket(ctx, "acme-srv01"); b.Platform != PlatformLinuxAMD64 {
		t.Fatalf("système %q", b.Platform)
	}
	// Une modification dans la console garde l'empreinte de ce qui est sur le poste.
	if err := st.SavePosteConfig(ctx, "acme-srv01", PlatformLinuxAMD64, "version: 1\n# console\n"); err != nil {
		t.Fatal(err)
	}
	if pc, _ := st.PosteConfig(ctx, "acme-srv01"); pc.PosteSHA != "ab12" {
		t.Fatalf("empreinte du poste perdue : %+v", pc)
	}
}

func TestPlatform(t *testing.T) {
	for _, c := range []struct {
		p            Platform
		goos, arch   string
		linux, valid bool
	}{
		{PlatformWindows, "windows", "amd64", false, true},
		{PlatformLinuxAMD64, "linux", "amd64", true, true},
		{PlatformLinuxARM64, "linux", "arm64", true, true},
		{"darwin-arm64", "darwin", "arm64", false, false},
	} {
		if c.p.OS() != c.goos || c.p.Arch() != c.arch || c.p.Linux() != c.linux || c.p.Valid() != c.valid || c.p.Label() == "" {
			t.Errorf("%q : %s %s %v %v", c.p, c.p.OS(), c.p.Arch(), c.p.Linux(), c.p.Valid())
		}
	}
}

// Un bucket retiré du suivi sort des listes et de Bucket, mais sa ligne, son usage et
// ses clés restent en base.
func TestRemoveBucket(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	s.EnsureClient(ctx, Client{Code: "acme", Name: "Acme"})
	for _, n := range []string{"acme-srv01", "acme-srv02"} {
		if err := s.ImportBucket(ctx, Bucket{Name: n, Region: "eu-central-1", ClientCode: "acme"}); err != nil {
			t.Fatal(err)
		}
	}
	s.UpsertUsage(ctx, []Usage{{Bucket: "acme-srv02", Day: "2026-12-01", PaddedBytes: 42}})
	s.AddKey(ctx, AccessKey{ID: "AKID2", UserName: "kura-acme-srv02", Bucket: "acme-srv02", CredentialName: "wasabi"})

	if err := s.RemoveBucket(ctx, "acme-srv02"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveBucket(ctx, "acme-srv02"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second retrait : %v", err)
	}
	if err := s.RemoveBucket(ctx, "inconnu"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bucket inconnu : %v", err)
	}
	if bs, _ := s.Buckets(ctx); len(bs) != 1 || bs[0].Name != "acme-srv01" {
		t.Fatalf("buckets suivis : %+v", bs)
	}
	if _, err := s.Bucket(ctx, "acme-srv02"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bucket retiré encore servi : %v", err)
	}
	r, err := s.RemovedBucket(ctx, "acme-srv02")
	if err != nil || r.RemovedAt.IsZero() {
		t.Fatalf("bucket retiré : %+v %v", r, err)
	}
	if _, err := s.RemovedBucket(ctx, "acme-srv01"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bucket suivi vu comme retiré : %v", err)
	}
	if rs, _ := s.RemovedBuckets(ctx); len(rs) != 1 || rs[0].Name != "acme-srv02" {
		t.Fatalf("buckets retirés : %+v", rs)
	}
	if u, _ := s.UsageRange(ctx, "acme-srv02", "2026-11-01", "2026-12-31"); len(u) != 1 {
		t.Fatalf("usage perdu : %+v", u)
	}
	if k, err := s.Key(ctx, "AKID2"); err != nil || k.Bucket != "acme-srv02" {
		t.Fatalf("clé perdue : %+v %v", k, err)
	}
}

func TestPosteNotes(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if err := s.SavePosteNotes(ctx, "inconnu", PosteNotes{ContactName: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bucket inconnu : %v", err)
	}
	if err := s.EnsureClient(ctx, Client{Code: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ImportBucket(ctx, Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme"}); err != nil {
		t.Fatal(err)
	}
	n, err := s.PosteNotes(ctx, "acme-srv01")
	if err != nil || !n.Empty() {
		t.Fatalf("champs vides attendus : %+v %v", n, err)
	}
	want := PosteNotes{ContactName: "Alice", ContactPhone: "01 23", KeyHolders: "Alice, Bob", KeyLocations: "coffre", RestoreNotes: "Sage d'abord"}
	for i := 0; i < 2; i++ { // création puis remplacement
		if err := s.SavePosteNotes(ctx, "acme-srv01", want); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.PosteNotes(ctx, "acme-srv01")
	if err != nil || got.UpdatedAt.IsZero() {
		t.Fatalf("%+v %v", got, err)
	}
	got.UpdatedAt = time.Time{}
	if got != want {
		t.Fatalf("champs : %+v", got)
	}
}

func TestFichesIssued(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if err := s.MarkFicheIssued(ctx, "inconnu", FicheIssued{Kind: "fiche"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bucket inconnu : %v", err)
	}
	if err := s.EnsureClient(ctx, Client{Code: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ImportBucket(ctx, Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.FichesIssued(ctx, "acme-srv01")
	if err != nil || len(got) != 0 {
		t.Fatalf("aucune remise attendue : %v %v", got, err)
	}
	for _, f := range []FicheIssued{
		{Kind: "fiche", Fingerprint: "aaa", Lang: "fr", How: "PDF"},
		{Kind: "fiche", Fingerprint: "bbb", Lang: "en", How: "impression"}, // remplace la précédente
		{Kind: "consigne", Fingerprint: "ccc", Lang: "fr", How: "Markdown"},
	} {
		if err := s.MarkFicheIssued(ctx, "acme-srv01", f); err != nil {
			t.Fatal(err)
		}
	}
	got, err = s.FichesIssued(ctx, "acme-srv01")
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if f := got["fiche"]; f.Fingerprint != "bbb" || f.Lang != "en" || f.How != "impression" || f.At.IsZero() {
		t.Fatalf("fiche : %+v", f)
	}
	if got["consigne"].Fingerprint != "ccc" {
		t.Fatalf("consigne : %+v", got["consigne"])
	}
}

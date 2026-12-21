package poste

import (
	"strings"
	"testing"
	"time"

	"github.com/E-C-G/kura-ctl/internal/store"
)

const verifyReport = "  # report:\n  #   type: healthchecks\n  #   url: credential:hc-verify  # URL de ping du check dédié, saisie à la création du paquet\n"

func TestTemplateVerify(t *testing.T) {
	for _, p := range []store.Platform{store.PlatformWindows, store.PlatformLinuxAMD64} {
		c, err := CheckFor(TemplateFor(bucket, p), bucket, p)
		if err != nil {
			t.Fatalf("%s : %v", p, err)
		}
		v := c.Verify
		if !v.Configured || v.Every != 7*24*time.Hour || v.SampleFiles != 20 || v.Dedicated || !v.Scheduled() {
			t.Fatalf("%s : %+v", p, v)
		}
		if v.EveryLabel() != "tous les 7 jours" || !strings.Contains(v.Summary(), "5 GB au plus, tous les jobs") {
			t.Errorf("%s : %q, %q", p, v.EveryLabel(), v.Summary())
		}
		if !strings.Contains(TemplateFor(bucket, p), verifyReport) {
			t.Errorf("%s : bilan dédié commenté absent du modèle", p)
		}
	}
}

func TestVerifyDedicatedReport(t *testing.T) {
	base := Template(bucket)
	ok := strings.Replace(base, verifyReport, "  report:\n    type: healthchecks\n    url: credential:hc-verify\n", 1)
	c, err := Check(ok, bucket)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Verify.Dedicated || len(c.Secrets) != 2 || c.Secrets[1].Name != "hc-verify" || c.Secrets[1].Field != "verify.report.url" {
		t.Fatalf("%+v %+v", c.Verify, c.Secrets)
	}
	for name, url := range map[string]string{
		"en clair":     "https://hc-ping.com/00000000-0000-0000-0000-000000000000",
		"clé du poste": "credential:wasabi",
	} {
		text := strings.Replace(ok, "url: credential:hc-verify", "url: "+url, 1)
		_, err := Check(text, bucket)
		if err == nil || !strings.Contains(err.Error(), "verify.report.url") {
			t.Errorf("%s : %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "hc-ping.com") {
			t.Errorf("%s : l'URL en clair revient dans l'erreur", name)
		}
	}
}

func TestVerifyOf(t *testing.T) {
	base := Template(bucket)
	// Section retirée entièrement : de la clé verify jusqu'à logging.
	without := base[:strings.Index(base, "verify:\n")] + base[strings.Index(base, "\nlogging:")+1:]
	cases := map[string]struct {
		text       string
		every      time.Duration
		configured bool
		label      string
	}{
		"modèle":       {base, 7 * 24 * time.Hour, true, "tous les 7 jours"},
		"un jour":      {strings.Replace(base, "every: 7d ", "every: 1d ", 1), 24 * time.Hour, true, "tous les jours"},
		"off":          {strings.Replace(base, "every: 7d ", "every: off", 1), 0, true, "non planifié"},
		"sans section": {without, 0, false, "non planifié"},
	}
	for name, c := range cases {
		v, ok := VerifyOf(c.text, store.PlatformWindows)
		if !ok || v.Every != c.every || v.Configured != c.configured || v.EveryLabel() != c.label {
			t.Errorf("%s : %+v %v", name, v, ok)
		}
	}
	if _, ok := VerifyOf("jobs: [", ""); ok {
		t.Error("configuration illisible acceptée")
	}
	if _, err := Check(strings.Replace(base, "every: 7d ", "every: 91d", 1), bucket); err == nil {
		t.Error("every au-delà de 90d accepté")
	}
}

// verify.sample_files: 0 : les jobs de fichiers testés finissent partiels (kura-agent 0.28).
func TestVerifyNoSampleWarning(t *testing.T) {
	base := Template(bucket)
	if c, err := Check(base, bucket); err != nil || len(verifyWarnings(c.Config)) != 0 {
		t.Fatalf("modèle de départ : %v %v", err, c.Warnings)
	}
	zero := strings.Replace(base, "  sample_files: 20 ", "  sample_files: 0  ", 1)
	c, err := Check(zero, bucket)
	if err != nil {
		t.Fatal(err)
	}
	warned := false
	for _, w := range c.Warnings {
		warned = warned || strings.Contains(w, "verify.sample_files: 0") && strings.Contains(w, c.Config.Jobs[0].ID) && strings.Contains(w, "partiel")
	}
	if !warned {
		t.Errorf("avertissement sample_files attendu : %v", c.Warnings)
	}
}

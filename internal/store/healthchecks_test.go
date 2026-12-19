package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestHCLinks(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	_ = s.EnsureClient(ctx, Client{Code: "acme", Name: "Acme"})
	for _, n := range []string{"acme-srv01", "acme-srv02"} {
		if err := s.ImportBucket(ctx, Bucket{Name: n, Region: "eu-central-1", ClientCode: "acme"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.LinkHC(ctx, "acme-srv01", "uk1", HCLinkAuto); err != nil {
		t.Fatal(err)
	}
	// Un check ne peut être lié qu'à un seul poste.
	if err := s.LinkHC(ctx, "acme-srv02", "uk1", HCLinkManual); !errors.Is(err, ErrHCTaken) {
		t.Fatalf("check lié à deux postes : %v", err)
	}
	now := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
	if err := s.SaveHCStates(ctx, []HCState{{Bucket: "acme-srv01", UniqueKey: "uk1", Status: "up", LastPing: now.Add(-time.Hour), ReadAt: now}}); err != nil {
		t.Fatal(err)
	}
	st, _ := s.HCStates(ctx)
	if h := st["acme-srv01"]; h.Status != "up" || !h.LastPing.Equal(now.Add(-time.Hour)) || !h.NextPing.IsZero() || !h.ReadAt.Equal(now) {
		t.Fatalf("%+v", h)
	}
	// Relier à un autre check efface l'état de l'ancien.
	if err := s.LinkHC(ctx, "acme-srv01", "uk2", HCLinkManual); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.HCStates(ctx); len(st) != 0 {
		t.Fatalf("état de l'ancien check gardé : %+v", st)
	}
	// Délié : le check est libre pour un autre poste, et le lien garde la trace.
	if err := s.UnlinkHC(ctx, "acme-srv01"); err != nil {
		t.Fatal(err)
	}
	if err := s.LinkHC(ctx, "acme-srv02", "uk2", HCLinkManual); err != nil {
		t.Fatal(err)
	}
	links, _ := s.HCLinks(ctx)
	if l := links["acme-srv01"]; l.UniqueKey != "" || l.How != HCUnlinked {
		t.Fatalf("%+v", l)
	}
	if l := links["acme-srv02"]; l.UniqueKey != "uk2" || l.How != HCLinkManual {
		t.Fatalf("%+v", l)
	}
	// Deux postes déliés à la main ne se gênent pas (unique_key NULL).
	if err := s.UnlinkHC(ctx, "acme-srv02"); err != nil {
		t.Fatal(err)
	}
}

func TestHCFlipsAndDays(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	_ = s.EnsureClient(ctx, Client{Code: "acme", Name: "Acme"})
	if err := s.ImportBucket(ctx, Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme"}); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 10, 26, 2, 0, 0, 0, time.UTC)
	fl := []HCFlip{{At: t0, Up: false}, {At: t0.Add(time.Hour), Up: true}}
	if n, err := s.AddHCFlips(ctx, "acme-srv01", fl); err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	// Déjà connus : ignorés.
	if n, _ := s.AddHCFlips(ctx, "acme-srv01", append(fl, HCFlip{At: t0.Add(2 * time.Hour)})); n != 1 {
		t.Fatalf("doublons : %d nouveaux", n)
	}
	if got, _ := s.HCFlips(ctx, "acme-srv01", time.Time{}, 2); len(got) != 2 || !got[0].At.Equal(t0.Add(2*time.Hour)) {
		t.Fatalf("%+v", got)
	}
	if got, _ := s.HCFlips(ctx, "acme-srv01", t0.Add(30*time.Minute), 0); len(got) != 2 {
		t.Fatalf("depuis : %+v", got)
	}
	// Un succès observé reste ; l'état de fin de jour suit le dernier relevé.
	_ = s.NoteHCDay(ctx, "acme-srv01", "2026-10-26", true, "")
	_ = s.NoteHCDay(ctx, "acme-srv01", "2026-10-26", false, "down")
	_ = s.NoteHCDay(ctx, "acme-srv01", "2026-10-27", false, "grace")
	days, _ := s.HCDays(ctx, "acme-srv01", "2026-10-01", "2026-10-31")
	if len(days) != 2 || !days[0].Success || days[0].EndStatus != "down" || days[1].Success {
		t.Fatalf("%+v", days)
	}
	if ok, read, err := s.HCSuccessDays(ctx, "acme-srv01", "2026-10-01", "2026-10-31"); err != nil || ok != 1 || read != 2 {
		t.Fatalf("%d %d %v", ok, read, err)
	}
	if ok, read, _ := s.HCSuccessDays(ctx, "acme-srv01", "2026-11-01", "2026-11-30"); ok != 0 || read != 0 {
		t.Fatal("mois sans relevé")
	}
}

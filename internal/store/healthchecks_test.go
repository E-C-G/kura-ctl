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

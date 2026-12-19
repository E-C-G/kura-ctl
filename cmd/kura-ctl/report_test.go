package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/E-C-G/kura-ctl/internal/fiche"
	"github.com/E-C-G/kura-ctl/internal/rapport"
	"github.com/E-C-G/kura-ctl/internal/store"
)

func TestReportCommand(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "kura-ctl.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st.SetClock(func() time.Time { return time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC) })
	_ = st.EnsureClient(ctx, store.Client{Code: "acme", Name: "Acme"})
	if err := st.ImportBucket(ctx, store.Bucket{Name: "acme-srv01", Region: "eu-central-2", ClientCode: "acme", Poste: "srv01"}); err != nil {
		t.Fatal(err)
	}
	_ = st.UpsertUsage(ctx, []store.Usage{{Bucket: "acme-srv01", Day: "2026-11-03", PaddedBytes: 5 << 30}})
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, rapport.Paris)
	// Le PDF que la console produirait aujourd'hui (version 1), calculé avant la commande.
	r, err := rapport.Build(ctx, st, "acme", rapport.Month{Year: 2026, Month: time.November}, now)
	if err != nil {
		t.Fatal(err)
	}
	want := rapport.PDF(r.Doc(rapport.ForClient, fiche.EN, rapport.Issue{Date: rapport.IssueDay(now), Version: 1}), rapport.IssueDay(now))
	st.Close()

	out := filepath.Join(dir, "r.pdf")
	var so, se bytes.Buffer
	if code := runReport([]string{"--data", dir, "--client", "acme", "--lang", "en", "-o", out}, &so, &se, now); code != 0 {
		t.Fatalf("code %d : %s", code, se.String())
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("la commande ne produit pas le PDF de la console")
	}
	sum := sha256.Sum256(got)
	if !strings.Contains(so.String(), hex.EncodeToString(sum[:])) {
		t.Fatalf("sortie : %s", so.String())
	}
	st, _ = store.Open(filepath.Join(dir, "kura-ctl.db"))
	defer st.Close()
	if issued, _ := st.ReportsIssued(ctx, "acme"); len(issued) != 1 || issued[0].How != "commande" || issued[0].SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("report_issued : %+v", issued)
	}
	for _, args := range [][]string{
		{"--data", dir, "--all", "--internal"},
		{"--data", dir},
		{"--data", dir, "--client", "acme", "--month", "2026-12"},
		{"--data", dir, "--client", "acme", "--lang", "de"},
		{"--data", filepath.Join(dir, "absent"), "--client", "acme"},
	} {
		se.Reset()
		if code := runReport(args, &so, &se, now); code == 0 || !strings.Contains(se.String(), "Rien n'a été produit") {
			t.Errorf("%v : accepté (%d) %s", args, code, se.String())
		}
	}
	zip := filepath.Join(dir, "m.zip")
	if code := runReport([]string{"--data", dir, "--all", "-o", zip}, &so, &se, now); code != 0 {
		t.Fatalf("--all : %s", se.String())
	}
	if b, _ := os.ReadFile(zip); !bytes.HasPrefix(b, []byte("PK")) {
		t.Fatal("zip illisible")
	}
}

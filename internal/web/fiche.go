package web

// EVO-07 : fiche de restauration par poste (page imprimable et Markdown, en français ou
// en anglais), consigne de garde des clés privées et ses fichiers témoins, champs
// complémentaires du poste. Tout se fait hors ligne : rien n'est lu ni écrit chez
// Wasabi ni sur le poste.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/E-C-G/kura-ctl/internal/jobs"

	"github.com/E-C-G/kura-ctl/internal/fiche"
	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/rapport"
	"github.com/E-C-G/kura-ctl/internal/store"
	"github.com/E-C-G/kura-ctl/internal/wasabi"
)

// setEditor : contact de l'éditeur imprimé sur les fiches (réglages).
const setEditor = "fiche_editor"

// ficheView : la fiche sur la page du bucket.
type ficheView struct {
	Blocked   string // fiche refusée (configuration absente ou à corriger)
	NoConfig  bool   // configuration absente : l'importer d'abord
	Encrypted bool   // consigne de garde des clés à remettre
	Witnesses []fiche.Key
	Notes     store.PosteNotes
	Sheet     issueState // dernière fiche remise
	Custody   issueState // dernière consigne remise
}

// issueState : la dernière fiche (ou consigne) remise, et si elle décrit encore le poste.
type issueState struct {
	Issued *store.FicheIssued // nil : jamais imprimée ni téléchargée
	Stale  bool               // ce qu'elle décrit a changé depuis : à réimprimer (ou à remettre)
}

func stateOf(issued map[string]store.FicheIssued, kind, current string) issueState {
	f, ok := issued[kind]
	if !ok {
		return issueState{}
	}
	return issueState{Issued: &f, Stale: f.Fingerprint != current}
}

func (s *Server) ficheFor(ctx context.Context, b store.Bucket) ficheView {
	v := ficheView{}
	v.Notes, _ = s.Store.PosteNotes(ctx, b.Name)
	issued, _ := s.Store.FichesIssued(ctx, b.Name)
	in, err := s.ficheInput(ctx, b, fiche.FR)
	if err != nil {
		v.Blocked, v.NoConfig = err.Error(), errors.Is(err, fiche.ErrNoConfig)
		// Une fiche déjà remise ne décrit plus un poste dont la fiche est refusée.
		v.Sheet = stateOf(issued, "fiche", "")
		return v
	}
	for _, k := range fiche.Keys(in.Checked.Config) {
		v.Encrypted = true
		if k.Type == "age" {
			v.Witnesses = append(v.Witnesses, k)
		}
	}
	v.Sheet = stateOf(issued, "fiche", fiche.Fingerprint(in))
	if v.Encrypted {
		v.Custody = stateOf(issued, "consigne", fiche.ConsigneFingerprint(in))
	}
	return v
}

// ficheAlerts : fiches à réimprimer et consignes à remettre, pour la vue d'ensemble.
// Seuls les postes dont une fiche ou une consigne a déjà été remise sont examinés.
func (s *Server) ficheAlerts(ctx context.Context, buckets []jobs.BucketSummary) []jobs.Alert {
	var out []jobs.Alert
	for _, bs := range buckets {
		issued, err := s.Store.FichesIssued(ctx, bs.Name)
		if err != nil || len(issued) == 0 {
			continue
		}
		v := s.ficheFor(ctx, bs.Bucket)
		link := "/buckets/" + bs.Name + "#fiche"
		if v.Sheet.Stale {
			msg := fmt.Sprintf("fiche de restauration à réimprimer : ce qu'elle décrit a changé depuis celle remise le %s", v.Sheet.Issued.At.Local().Format("02/01/2006"))
			if v.Blocked != "" {
				msg = "fiche de restauration à réimprimer, refusée pour l'instant : " + v.Blocked
			}
			out = append(out, jobs.Alert{Severity: wasabi.Medium, Bucket: bs.Name, Message: msg, Link: link, LinkText: "Ouvrir la fiche"})
		}
		if v.Custody.Stale {
			out = append(out, jobs.Alert{Severity: wasabi.Medium, Bucket: bs.Name, Link: link, LinkText: "Ouvrir la consigne",
				Message: fmt.Sprintf("consigne de garde des clés à remettre au client : destinataires age ou gpg, détenteurs ou lieux changés depuis celle remise le %s", v.Custody.Issued.At.Local().Format("02/01/2006"))})
		}
	}
	return out
}

// markIssued note la remise d'une fiche ou d'une consigne, avec l'empreinte du document.
func (s *Server) markIssued(ctx context.Context, b store.Bucket, kind string, d fiche.Doc, how string) {
	if err := s.Store.MarkFicheIssued(ctx, b.Name, store.FicheIssued{Kind: kind, Fingerprint: d.Fingerprint, Lang: string(d.Lang), How: how}); err != nil {
		s.Log.Warn("remise de la fiche non notée", "bucket", b.Name, "err", err)
	}
}

// ficheInput : ce que la console sait du poste. Refus si la configuration du poste est
// absente (installé avant l'import, lot 6) ou refusée par les règles actuelles.
func (s *Server) ficheInput(ctx context.Context, b store.Bucket, lang fiche.Lang) (fiche.Input, error) {
	pc, err := s.Store.PosteConfig(ctx, b.Name)
	if errors.Is(err, store.ErrNotFound) {
		return fiche.Input{}, fiche.ErrNoConfig
	}
	if err != nil {
		return fiche.Input{}, err
	}
	checked, err := poste.Check(pc.YAML, b)
	if err != nil {
		return fiche.Input{}, fmt.Errorf("configuration du poste à corriger avant la fiche : %w", err)
	}
	in := fiche.Input{Bucket: b, Config: pc, Checked: checked, Now: s.now(), Lang: lang}
	if b.SettingsJSON != "" {
		var st wasabi.Settings
		if json.Unmarshal([]byte(b.SettingsJSON), &st) == nil {
			if st.ReadAt.IsZero() {
				st.ReadAt = b.AuditedAt
			}
			in.Settings = &st
		}
	}
	if in.Keys, err = s.Store.Keys(ctx, b.Name); err != nil {
		return fiche.Input{}, err
	}
	if in.Notes, err = s.Store.PosteNotes(ctx, b.Name); err != nil {
		return fiche.Input{}, err
	}
	in.Editor, _ = s.Store.Setting(ctx, setEditor, "")
	if cs, err := s.Store.Clients(ctx); err == nil {
		for _, c := range cs {
			if c.Code == b.ClientCode {
				in.ClientName = c.Name
			}
		}
	}
	// Compte Wasabi : seulement s'il est déjà connu (aucun appel à Wasabi pour la fiche).
	if o := s.current(); o != nil {
		o.mu.Lock()
		if o.id != nil {
			in.AccountID = o.id.AccountID
		}
		o.mu.Unlock()
	}
	return in, nil
}

// ficheDoc : la fiche ou la consigne, selon kind.
func (s *Server) ficheDoc(ctx context.Context, b store.Bucket, kind string, lang fiche.Lang) (fiche.Doc, fiche.Input, error) {
	in, err := s.ficheInput(ctx, b, lang)
	if err != nil {
		return fiche.Doc{}, in, err
	}
	var d fiche.Doc
	if kind == "consigne" {
		d, err = fiche.Consigne(in)
	} else {
		d, err = fiche.Build(in)
	}
	return d, in, err
}

type fichePage struct {
	Bucket  store.Bucket
	Kind    string // fiche ou consigne
	Lang    fiche.Lang
	Other   fiche.Lang
	Doc     fiche.Doc
	Blocked string
	NoCfg   bool
}

func kindLabel(kind string) string {
	if kind == "consigne" {
		return "consigne de garde des clés"
	}
	return "fiche de restauration"
}

// fichePageHandler : page imprimable (fiche ou consigne). L'affichage, qui sert à
// l'impression, est noté au journal avec l'empreinte de ce qui est décrit.
func (s *Server) fichePageHandler(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		b, err := s.Store.Bucket(ctx, r.PathValue("name"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		lang := fiche.ParseLang(r.URL.Query().Get("langue"))
		p := fichePage{Bucket: b, Kind: kind, Lang: lang, Other: map[fiche.Lang]fiche.Lang{fiche.FR: fiche.EN, fiche.EN: fiche.FR}[lang]}
		title := strings.ToUpper(kindLabel(kind)[:1]) + kindLabel(kind)[1:] + " · " + b.Name
		d, _, err := s.ficheDoc(ctx, b, kind, lang)
		if err != nil {
			p.Blocked, p.NoCfg = err.Error(), errors.Is(err, fiche.ErrNoConfig)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusConflict)
			s.render(w, r, "fiche", view{Title: title, Nav: "buckets", Data: p})
			return
		}
		p.Doc = d
		_ = s.Store.Audit(ctx, kindLabel(kind)+" affichée pour impression", b.Name, store.ResultOK,
			fmt.Sprintf("%s, empreinte %s", lang.Label(), d.Fingerprint))
		s.render(w, r, "fiche", view{Title: title, Nav: "buckets", Data: p})
	}
}

// ficheFile : nom du fichier téléchargé (fiche ou consigne), selon la langue.
func ficheFile(kind string, lang fiche.Lang, name, day, ext string) string {
	prefix := map[string]string{"fiche": "fiche-restauration", "consigne": "consigne-cles"}[kind]
	if lang == fiche.EN {
		prefix = map[string]string{"fiche": "restore-sheet", "consigne": "key-custody"}[kind]
	}
	return fmt.Sprintf("%s-%s-%s.%s", prefix, name, day, ext)
}

// ficheDownload : téléchargement en Markdown ou en PDF (fiche ou consigne), noté au
// journal et comme dernière remise du poste.
func (s *Server) ficheDownload(kind, format string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		b, err := s.Store.Bucket(ctx, r.PathValue("name"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		lang := fiche.ParseLang(r.URL.Query().Get("langue"))
		d, _, err := s.ficheDoc(ctx, b, kind, lang)
		if err != nil {
			http.Error(w, "Rien n'a été téléchargé : "+err.Error(), http.StatusConflict)
			return
		}
		day := s.now().Format("20060102")
		switch format {
		case "pdf":
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Disposition", `attachment; filename="`+ficheFile(kind, lang, b.Name, day, "pdf")+`"`)
			d.NoBrand = s.noKuraBrand(ctx)
			_, _ = w.Write(d.PDF(s.now()))
		default:
			w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="`+ficheFile(kind, lang, b.Name, day, "md")+`"`)
			_, _ = w.Write([]byte(d.Markdown()))
		}
		how := map[string]string{"pdf": "PDF", "md": "Markdown"}[format]
		s.markIssued(ctx, b, kind, d, how)
		_ = s.Store.Audit(ctx, kindLabel(kind)+" téléchargée ("+how+")", b.Name, store.ResultOK,
			fmt.Sprintf("%s, empreinte %s", lang.Label(), d.Fingerprint))
	}
}

// fichePrinted : le bouton « Imprimer » de la page note l'impression avant d'ouvrir la
// boîte d'impression du navigateur. Refus si ce que décrit la page a changé depuis son
// affichage : la page est à recharger.
func (s *Server) fichePrinted(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		b, err := s.Store.Bucket(ctx, r.PathValue("name"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		lang := fiche.ParseLang(r.PostFormValue("langue"))
		d, _, err := s.ficheDoc(ctx, b, kind, lang)
		if err != nil {
			http.Error(w, "Impression non notée : "+err.Error(), http.StatusConflict)
			return
		}
		if r.PostFormValue("empreinte") != d.Fingerprint {
			http.Error(w, "Impression non notée : ce que décrit la page a changé depuis son affichage. Recharger la page, puis imprimer.", http.StatusConflict)
			return
		}
		s.markIssued(ctx, b, kind, d, "impression")
		_ = s.Store.Audit(ctx, kindLabel(kind)+" imprimée", b.Name, store.ResultOK,
			fmt.Sprintf("%s, empreinte %s", lang.Label(), d.Fingerprint))
		w.WriteHeader(http.StatusNoContent)
	}
}

// fileUnsafe : caractères retirés d'un nom de fichier (code client).
var fileUnsafe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// clientFiches : recueil « Toutes les fiches » d'un client, un seul PDF, une fiche par
// poste suivi ; un poste dont la fiche est refusée est nommé en page de garde. Chaque
// fiche incluse est notée comme remise.
func (s *Server) clientFiches(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	code := r.PathValue("code")
	lang := fiche.ParseLang(r.URL.Query().Get("langue"))
	buckets, err := s.Store.Buckets(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	client := code
	if cs, err := s.Store.Clients(ctx); err == nil {
		for _, c := range cs {
			if c.Code == code && c.Name != "" && c.Name != code {
				client = c.Name + " (" + code + ")"
			}
		}
	}
	var entries []fiche.Entry
	var docs []fiche.Doc
	var included []store.Bucket
	for _, b := range buckets {
		if b.ClientCode != code {
			continue
		}
		e := fiche.Entry{Bucket: b.Name, Poste: b.Poste}
		d, _, err := s.ficheDoc(ctx, b, "fiche", lang)
		switch {
		case errors.Is(err, fiche.ErrNoConfig):
			e.Refused = map[fiche.Lang]string{fiche.FR: "configuration du poste absente de la console : l'importer d'abord",
				fiche.EN: "no machine configuration in the console: import it first"}[lang]
		case err != nil:
			e.Refused = map[fiche.Lang]string{fiche.FR: "configuration du poste à corriger dans la console",
				fiche.EN: "machine configuration to fix in the console"}[lang]
		default:
			e.Fingerprint = d.Fingerprint
			docs = append(docs, d)
			included = append(included, b)
		}
		entries = append(entries, e)
	}
	if len(entries) == 0 {
		http.NotFound(w, r)
		return
	}
	if len(docs) == 0 {
		http.Error(w, "Rien n'a été téléchargé : aucun poste de ce client n'a de configuration valable dans la console. Importer d'abord la configuration des postes.", http.StatusConflict)
		return
	}
	now := s.now()
	cover := fiche.Cover(lang, client, entries, now)
	prefix := map[fiche.Lang]string{fiche.FR: "fiches-restauration", fiche.EN: "restore-sheets"}[lang]
	file := fmt.Sprintf("%s-%s-%s.pdf", prefix, fileUnsafe.ReplaceAllString(code, "_"), now.Format("20060102"))
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+file+`"`)
	book := append([]fiche.Doc{cover}, docs...)
	for i := range book {
		book[i].NoBrand = s.noKuraBrand(r.Context())
	}
	_, _ = w.Write(fiche.PDFBook(cover.Title, now, book...))
	var names []string
	for i, b := range included {
		s.markIssued(ctx, b, "fiche", docs[i], "recueil PDF du client")
		_ = s.Store.Audit(ctx, "fiche de restauration téléchargée (recueil PDF du client)", b.Name, store.ResultOK,
			fmt.Sprintf("%s, empreinte %s", lang.Label(), docs[i].Fingerprint))
		names = append(names, b.Name)
	}
	_ = s.Store.Audit(ctx, "recueil des fiches de restauration téléchargé", "client "+code, store.ResultOK,
		fmt.Sprintf("%s, %d fiche(s) : %s ; %d refusée(s)", lang.Label(), len(docs), strings.Join(names, ", "), len(entries)-len(docs)))
}

// clientSheets : par client, les postes et l'état de leurs fiches (vue d'ensemble).
type clientSheets struct {
	Code    string
	Postes  int
	Stale   int // à réimprimer
	Never   int // jamais remises
	Blocked int // refusées (configuration absente ou à corriger)
}

func (s *Server) clientSheetsFor(ctx context.Context, buckets []jobs.BucketSummary) []clientSheets {
	by := map[string]*clientSheets{}
	for _, bs := range buckets {
		c := by[bs.ClientCode]
		if c == nil {
			c = &clientSheets{Code: bs.ClientCode}
			by[bs.ClientCode] = c
		}
		c.Postes++
		v := s.ficheFor(ctx, bs.Bucket)
		switch {
		case v.Blocked != "":
			c.Blocked++
		case v.Sheet.Issued == nil:
			c.Never++
		case v.Sheet.Stale:
			c.Stale++
		}
	}
	out := make([]clientSheets, 0, len(by))
	for _, c := range by {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// ficheWitness : fichier témoin de la clé age numéro n, chiffré pour elle seule.
func (s *Server) ficheWitness(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 1 {
		http.NotFound(w, r)
		return
	}
	in, err := s.ficheInput(ctx, b, fiche.FR)
	if err != nil {
		http.Error(w, "Rien n'a été téléchargé : "+err.Error(), http.StatusConflict)
		return
	}
	name, data, err := fiche.Witness(in.Checked.Config, n)
	if err != nil {
		http.Error(w, "Rien n'a été téléchargé : "+err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = w.Write(data)
	_ = s.Store.Audit(ctx, "fichier témoin de la consigne téléchargé", b.Name, store.ResultOK,
		fmt.Sprintf("%s, clé age n° %d, empreinte %s", name, n, fiche.ConsigneFingerprint(in)))
}

// noteFields : champs complémentaires du poste, dans l'ordre du formulaire.
var noteFields = []struct{ key, label string }{
	{"contact_name", "contact chez le client"},
	{"contact_phone", "téléphone du contact"},
	{"key_holders", "détenteurs des clés privées"},
	{"key_locations", "où ils les gardent"},
	{"restore_notes", "remarques de restauration"},
}

func notesFrom(r *http.Request) store.PosteNotes {
	v := func(k string) string { return strings.TrimSpace(strings.ReplaceAll(r.PostFormValue(k), "\r\n", "\n")) }
	return store.PosteNotes{ContactName: v("contact_name"), ContactPhone: v("contact_phone"), KeyHolders: v("key_holders"),
		KeyLocations: v("key_locations"), RestoreNotes: v("restore_notes")}
}

func noteValue(n store.PosteNotes, key string) string {
	return map[string]string{"contact_name": n.ContactName, "contact_phone": n.ContactPhone, "key_holders": n.KeyHolders,
		"key_locations": n.KeyLocations, "restore_notes": n.RestoreNotes}[key]
}

// ficheNotesSubmit : champs complémentaires du poste. Nom du bucket à retaper ; un
// texte qui ressemble à un secret est refusé ; une ligne d'audit nomme les champs
// changés.
func (s *Server) ficheNotesSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	back := "/buckets/" + b.Name + "#fiche"
	n := notesFrom(r)
	for _, f := range noteFields {
		if err := fiche.CheckNote(f.label, noteValue(n, f.key)); err != nil {
			s.flash(r, "Rien n'a été enregistré : "+err.Error()+".")
			redirect(w, r, back)
			return
		}
	}
	if !confirmed(r, b) {
		s.flash(r, "Rien n'a été enregistré : pour confirmer, retaper exactement le nom du bucket.")
		redirect(w, r, back)
		return
	}
	old, err := s.Store.PosteNotes(ctx, b.Name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var changed []string
	for _, f := range noteFields {
		if noteValue(old, f.key) != noteValue(n, f.key) {
			changed = append(changed, f.label)
		}
	}
	if len(changed) == 0 {
		s.flash(r, "Aucun changement.")
		redirect(w, r, back)
		return
	}
	if err := s.Store.SavePosteNotes(ctx, b.Name, n); err != nil {
		s.fail(w, r, err)
		return
	}
	_ = s.Store.Audit(ctx, "champs de la fiche de restauration modifiés", b.Name, store.ResultOK, strings.Join(changed, ", "))
	s.flash(r, "Champs de la fiche enregistrés : la fiche imprimée avant ce changement est à réimprimer.")
	redirect(w, r, back)
}

// editorSubmit : contact de l'éditeur imprimé sur les fiches.
func (s *Server) editorSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := strings.TrimSpace(strings.ReplaceAll(r.PostFormValue("editor"), "\r\n", "\n"))
	if err := fiche.CheckNote("contact de l'éditeur", v); err != nil {
		s.render(w, r, "settings", view{Title: "Réglages", Nav: "settings", Error: "Rien n'a été enregistré : " + err.Error() + ".", Data: s.settingsData(ctx)})
		return
	}
	if err := s.Store.SetSetting(ctx, setEditor, v); err != nil {
		s.fail(w, r, err)
		return
	}
	_ = s.Store.Audit(ctx, "réglages", "contact de l'éditeur", store.ResultOK, "imprimé sur les fiches de restauration")
	s.flash(r, "Contact de l'éditeur enregistré.")
	redirect(w, r, "/settings")
}

// noKuraBrand : PDF sans la marque « Sauvegarde Kura » (Réglages › En-tête des rapports).
func (s *Server) noKuraBrand(ctx context.Context) bool {
	co, err := rapport.LoadCompany(ctx, s.Store)
	return err == nil && co.NoBrand
}

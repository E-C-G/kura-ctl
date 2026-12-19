package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/E-C-G/kura-ctl/internal/store"
)

// Retirer du suivi un bucket supprimé chez Wasabi. La console ne supprime jamais de
// bucket : elle constate qu'il n'existe plus (liste du compte relue à l'instant) et
// cesse de le relever. Sa ligne reste en base avec son usage, ses clés et sa
// configuration (historique, facturation des 90 jours) ; le journal d'audit le note.

type removeView struct {
	Bucket   store.Bucket
	Blocked  string    // retrait impossible (et pourquoi)
	Keys     []keyView // clés du poste encore actives chez Wasabi
	UserName string    // utilisateur du poste chez Wasabi (kura-<bucket>)
}

// removeFor vérifie à l'instant, chez Wasabi, que le retrait est possible : le bucket
// n'est plus dans la liste du compte, et aucune clé créée par la console pour lui n'est
// encore active (après le retrait, la page du bucket n'existe plus pour la désactiver).
func (s *Server) removeFor(ctx context.Context, o *unlocked, b store.Bucket) removeView {
	v := removeView{Bucket: b}
	lctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	all, err := o.account.ListBuckets(lctx)
	cancel()
	if err != nil {
		v.Blocked = "Liste des buckets illisible chez Wasabi (" + err.Error() + ") : impossible de vérifier que le bucket a été supprimé. Rien n'a été retiré."
		return v
	}
	for _, x := range all {
		if x.Name == b.Name {
			v.Blocked = "Le bucket existe encore chez Wasabi : rien à retirer. Cette action ne sert qu'à un bucket supprimé chez Wasabi (la console ne supprime jamais de bucket)."
			return v
		}
	}
	kv := s.keysFor(ctx, o, b)
	v.UserName = kv.UserName
	if !kv.Admin.OK {
		v.Blocked = "Clés du poste illisibles chez Wasabi (" + kv.Admin.Reason + ") : impossible de vérifier qu'aucune n'est encore active. Rien n'a été retiré."
		return v
	}
	if kv.Error != "" {
		v.Blocked = "Clés du poste illisibles chez Wasabi (" + kv.Error + ") : impossible de vérifier qu'aucune n'est encore active. Rien n'a été retiré."
		return v
	}
	for _, k := range kv.Keys {
		if k.Live == "active" {
			v.Keys = append(v.Keys, k)
		}
	}
	if len(v.Keys) > 0 {
		v.Blocked = fmt.Sprintf("%d clé(s) du poste encore active(s) chez Wasabi : les désactiver d'abord (page du bucket, « Clés du poste ») ; elles ne servent plus à rien sans le bucket.", len(v.Keys))
	}
	return v
}

func (s *Server) removePreview(w http.ResponseWriter, r *http.Request) {
	o := s.current()
	if o == nil {
		redirect(w, r, "/unlock")
		return
	}
	b, err := s.Store.Bucket(r.Context(), r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	v := s.removeFor(r.Context(), o, b)
	s.render(w, r, "remove", view{Title: "Retirer du suivi · " + b.Name, Nav: "buckets", Data: v})
}

func (s *Server) removeApply(w http.ResponseWriter, r *http.Request) {
	o := s.current()
	if o == nil {
		redirect(w, r, "/unlock")
		return
	}
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	v := s.removeFor(ctx, o, b) // vérifié de nouveau : l'aperçu peut dater
	again := func(msg string) {
		s.render(w, r, "remove", view{Title: "Retirer du suivi · " + b.Name, Nav: "buckets", Error: msg, Data: v})
	}
	if v.Blocked != "" {
		again(v.Blocked)
		return
	}
	if !confirmed(r, b) {
		again("Rien n'a été retiré : pour confirmer, retaper exactement le nom du bucket.")
		return
	}
	if err := s.Store.RemoveBucket(ctx, b.Name); err != nil {
		_ = s.Store.Audit(ctx, "bucket retiré du suivi", b.Name, store.ResultError, err.Error())
		again("Rien n'a été retiré : " + err.Error())
		return
	}
	detail := "absent de la liste du compte Wasabi (vérifié à l'instant), aucune clé du poste active ; usage, clés et configuration conservés en base"
	_ = s.Store.Audit(ctx, "bucket retiré du suivi", b.Name, store.ResultOK, detail)
	msg := "Bucket " + b.Name + " retiré du suivi : il n'est plus relevé ni compté dans la vue d'ensemble ; son historique reste en base."
	if v.UserName != "" {
		msg += " L'utilisateur " + v.UserName + " existe peut-être encore chez Wasabi : le supprimer dans la console Wasabi s'il ne sert plus (kura-ctl ne supprime pas d'utilisateur)."
	}
	s.flash(r, msg)
	redirect(w, r, "/buckets")
}

// missingAtWasabi : le dernier relevé ou la dernière collecte ont trouvé le bucket absent.
func missingAtWasabi(b store.Bucket) bool {
	return strings.Contains(b.AuditError, "bucket introuvable") || strings.Contains(b.CollectError, "bucket introuvable") ||
		strings.Contains(b.AuditError, "NoSuchBucket") || strings.Contains(b.CollectError, "NoSuchBucket")
}

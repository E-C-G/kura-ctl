package fiche

import "time"

// Entry : un poste du recueil des fiches d'un client.
type Entry struct {
	Bucket      string
	Poste       string
	Fingerprint string // fiche incluse
	Refused     string // fiche refusée, et pourquoi
}

// Cover : page de garde du recueil « Toutes les fiches » d'un client (une fiche par
// poste) ; les postes dont la fiche est refusée y sont nommés, avec la raison.
func Cover(l Lang, client string, entries []Entry, now time.Time) Doc {
	if l == "" {
		l = FR
	}
	d := Doc{Lang: l}
	d.Title = l.pick("Fiches de restauration · ", "Restore sheets · ") + client
	d.Subtitle = l.pick("Une fiche par poste, à ranger hors des postes (classeur papier, coffre numérique du client). Aucune ne contient de secret.",
		"One sheet per machine, to keep away from the machines (paper binder, the client's digital vault). None contains a secret.")
	d.Meta = []Meta{{l.pick("Client", "Client"), client}, {l.pick("Recueil du", "Dated"), dateTime(l, now)}}
	var in, out [][]string
	for _, e := range entries {
		name := e.Poste
		if name == "" {
			name = e.Bucket
		}
		if e.Refused != "" {
			out = append(out, []string{name, e.Bucket, e.Refused})
		} else {
			in = append(in, []string{name, e.Bucket, FingerprintShort(e.Fingerprint)})
		}
	}
	s := d.add("contenu", l.pick("Postes", "Machines"))
	if len(in) == 0 {
		s.para(l.pick("Aucune fiche dans ce recueil.", "No sheet in this binder."))
	}
	s.table([]string{l.pick("Poste", "Machine"), "Bucket", l.pick("Empreinte", "Fingerprint")}, in)
	if len(out) > 0 {
		s.warn(l.pick("Fiches absentes de ce recueil, à compléter dans la console avant de l'imprimer :",
			"Sheets missing from this binder, to complete in the console before printing it:"))
		s.table([]string{l.pick("Poste", "Machine"), "Bucket", l.pick("Raison", "Reason")}, out)
	}
	d.Footer = l.pick("Recueil produit par kura-ctl. Chaque fiche porte l'empreinte de ce qu'elle décrit : une fiche dont l'empreinte diffère de celle de la console est à réimprimer.",
		"Produced by kura-ctl. Each sheet carries the fingerprint of what it describes: a sheet whose fingerprint differs from the console's must be reprinted.")
	return d
}

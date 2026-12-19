package fiche

import (
	"regexp"
	"strings"

	"github.com/E-C-G/kura-ctl/internal/store"
)

// shell : écriture des commandes pour le système du poste (Windows : invite de
// commandes « Exécuter en tant qu'administrateur » ; Linux : terminal, avec sudo).
type shell struct{ windows bool }

func shellOf(p store.Platform) shell { return shell{windows: !p.Linux()} }

// agent : kura-agent installé sur le poste. Sous Windows, install le copie dans
// C:\Program Files\Kura, hors du PATH.
func (sh shell) agent() string {
	if sh.windows {
		return `"C:\Program Files\Kura\kura-agent.exe"`
	}
	return "sudo kura-agent"
}

// newAgent : kura-agent sur une machine neuve, avant install (dossier du zip de la
// release sous Windows, paquet Debian installé sous Linux).
func (sh shell) newAgent() string {
	if sh.windows {
		return "kura-agent.exe"
	}
	return "sudo kura-agent"
}

var plainArg = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

// quote : un argument (chemin…), entre guillemets s'il le faut. Sous Windows, toujours
// entre guillemets doubles (espaces, < et > des valeurs à remplacer) ; sous Linux,
// entre apostrophes s'il contient autre chose que des caractères sûrs.
func (sh shell) quote(s string) string {
	if sh.windows {
		return `"` + s + `"`
	}
	if plainArg.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// path : chemin écrit comme sur le système du poste (barres obliques inverses sous
// Windows, D:/Donnees → D:\Donnees).
func (sh shell) path(p string) string {
	if sh.windows {
		return strings.ReplaceAll(p, "/", `\`)
	}
	return p
}

func (sh shell) join(dir string, names ...string) string {
	sep := "/"
	if sh.windows {
		sep = `\`
	}
	out := strings.TrimRight(sh.path(dir), sep)
	for _, n := range names {
		out += sep + n
	}
	return out
}

// staging : zone de préparation de kura-agent (chemin de ${STAGING:<id>} sur le poste).
func (sh shell) staging(id string) string {
	if sh.windows {
		return `C:\ProgramData\Kura\staging\` + id
	}
	return "/var/lib/kura/staging/" + id
}

// configFile : configuration installée sur le poste.
func (sh shell) configFile() string {
	if sh.windows {
		return `C:\ProgramData\Kura\config.yaml`
	}
	return "/etc/kura/config.yaml"
}

// restoreDir : dossier de restauration d'exemple, vide et hors des sources des jobs.
func (sh shell) restoreDir(l Lang) string {
	if sh.windows {
		return l.pick(`E:\Restauration`, `E:\Restore`)
	}
	return l.pick("/mnt/restauration", "/mnt/restore")
}

// newConfig : configuration copiée sur une machine neuve, avant install.
func (sh shell) newConfig() string {
	if sh.windows {
		return `C:\Kura\config.yaml`
	}
	return "/root/kura/config.yaml"
}

func dateHolder(l Lang) string { return l.pick("AAAA-MM-JJ", "YYYY-MM-DD") }

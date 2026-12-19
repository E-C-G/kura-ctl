package fiche

// Les commandes kura-agent de la fiche sont rejouées, sans réseau, contre l'analyseur
// d'options de la série de kura-agent importée par la console (go.mod) : les options
// sont relues dans les sources de cmd/kura-agent de cette série (paquet main, non
// importable), puis les règles de combinaison de restore, recopiées ici, sont tenues
// en phase par une empreinte du texte d'origine. Une montée de série qui change ces
// règles fait échouer ce test : mettre à jour la copie (agentRules) et l'empreinte.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/store"
)

// restoreRulesSHA : empreinte du switch des combinaisons d'options de runRestore
// (cmd/kura-agent/restore.go) dans la série importée.
const restoreRulesSHA = "ce5c0c47e1d5d830717154489f0d2e134a0e3558c8e6b3c6707131276ff31108"

type agentCLI struct {
	restoreFlags map[string]bool // nom → option booléenne
	restoreValue map[string]bool // options suivies d'une valeur (splitPositional)
	importFlags  map[string]bool
	rulesSHA     string
}

func agentSources(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/E-C-G/kura-agent").Output()
	if err != nil {
		t.Fatalf("sources de kura-agent introuvables (go list -m) : %v", err)
	}
	return filepath.Join(strings.TrimSpace(string(out)), "cmd", "kura-agent")
}

func parseFunc(t *testing.T, fset *token.FileSet, file, name string) *ast.FuncDecl {
	t.Helper()
	f, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == name {
			return fn
		}
	}
	t.Fatalf("%s absent de %s", name, file)
	return nil
}

// flagsOf : options déclarées par fs.Bool / fs.String dans une fonction.
func flagsOf(fn *ast.FuncDecl) map[string]bool {
	out := map[string]bool{}
	ast.Inspect(fn, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "fs" {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		name, _ := strconv.Unquote(lit.Value)
		switch sel.Sel.Name {
		case "Bool":
			out[name] = true
		case "String":
			out[name] = false
		}
		return true
	})
	return out
}

func loadAgentCLI(t *testing.T) agentCLI {
	t.Helper()
	dir := agentSources(t)
	fset := token.NewFileSet()
	run := parseFunc(t, fset, filepath.Join(dir, "restore.go"), "runRestore")
	cli := agentCLI{restoreFlags: flagsOf(run), restoreValue: map[string]bool{},
		importFlags: flagsOf(parseFunc(t, fset, filepath.Join(dir, "import.go"), "cmdImport"))}
	ast.Inspect(run, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "splitPositional" && len(call.Args) == 2 {
				if cl, ok := call.Args[1].(*ast.CompositeLit); ok {
					for _, e := range cl.Elts {
						kv := e.(*ast.KeyValueExpr)
						k, _ := strconv.Unquote(kv.Key.(*ast.BasicLit).Value)
						cli.restoreValue[k] = kv.Value.(*ast.Ident).Name == "true"
					}
				}
			}
		}
		if sw, ok := n.(*ast.SwitchStmt); ok && sw.Tag == nil && cli.rulesSHA == "" {
			var b bytes.Buffer
			_ = printer.Fprint(&b, fset, sw)
			h := sha256.Sum256(b.Bytes())
			cli.rulesSHA = hex.EncodeToString(h[:])
		}
		return true
	})
	if len(cli.restoreFlags) == 0 || len(cli.importFlags) == 0 || len(cli.restoreValue) == 0 {
		t.Fatalf("options de kura-agent illisibles : %+v", cli)
	}
	return cli
}

// splitPositional : copie de celle de restore.go (chemin où qu'il soit).
func splitPositional(args []string, withValue map[string]bool) (pos []string, flags []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flags = append(flags, a)
			name := strings.TrimLeft(a, "-")
			if !strings.Contains(name, "=") && withValue[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		pos = append(pos, a)
	}
	return pos, flags
}

func newFlagSet(name string, defs map[string]bool) (*flag.FlagSet, map[string]*bool, map[string]*string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	bools, strs := map[string]*bool{}, map[string]*string{}
	for n, isBool := range defs {
		if isBool {
			bools[n] = fs.Bool(n, false, "")
		} else {
			strs[n] = fs.String(n, "", "")
		}
	}
	return fs, bools, strs
}

var dateArg = regexp.MustCompile(`^(AAAA-MM-JJ|YYYY-MM-DD|\d{4}-\d{2}-\d{2}( \d{2}:\d{2})?)$`)

// checkRestore : ce que runRestore accepte avant de lire la configuration.
func (c agentCLI) checkRestore(args []string) string {
	pos, flags := splitPositional(args, c.restoreValue)
	fs, b, s := newFlagSet("restore", c.restoreFlags)
	if err := fs.Parse(flags); err != nil {
		return "options : " + err.Error()
	}
	if fs.NArg() > 0 {
		return "argument en trop après les options : " + strings.Join(fs.Args(), " ")
	}
	versions, list, all, inPlace, replace := *b["versions"], *b["list"], *b["all"], *b["in-place"], *b["replace"]
	at, to := *s["at"], *s["to"]
	// agentRules : recopie du switch de runRestore (empreinte restoreRulesSHA).
	switch {
	case len(pos) > 1:
		return "un seul chemin à la fois"
	case all && len(pos) == 1:
		return "--all ou un chemin, pas les deux"
	case !all && len(pos) == 0:
		return "chemin à restaurer manquant (ou --all)"
	case versions && list:
		return "--versions ou --list, pas les deux"
	case versions && (all || at != ""):
		return "--versions vaut pour un fichier, sans --all ni --at"
	case versions && (to != "" || inPlace):
		return "--versions n'écrit rien : sans --to ni --in-place"
	case inPlace && to != "":
		return "--to ou --in-place, pas les deux"
	case replace && !inPlace:
		return "--replace s'emploie avec --in-place"
	case !versions && !list && to == "" && !inPlace:
		return "destination manquante"
	}
	if at != "" && !dateArg.MatchString(at) {
		return "date illisible : " + at
	}
	return ""
}

// checkImport : ce que cmdImport accepte (flag standard : le fichier après les options).
func (c agentCLI) checkImport(args []string) string {
	fs, _, _ := newFlagSet("import", c.importFlags)
	if err := fs.Parse(args); err != nil {
		return "options : " + err.Error()
	}
	if fs.NArg() != 1 {
		return "usage : kura-agent import FICHIER.kura [--config FICHIER] [--no-test] [--force] [--keep]"
	}
	return ""
}

// split : découpe une ligne de commande (guillemets doubles sous Windows, apostrophes
// sous Linux).
func split(line string) []string {
	var out []string
	var cur strings.Builder
	in, quote := false, rune(0)
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '"' || r == '\'':
			quote, in = r, true
		case r == ' ':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}

// agentCommands : lignes kura-agent des blocs de commandes d'un document.
func agentCommands(d Doc) [][]string {
	var out [][]string
	for _, s := range d.Sections {
		for _, b := range s.Blocks {
			for _, l := range b.Lines {
				args := split(l)
				if len(args) > 0 && args[0] == "sudo" {
					args = args[1:]
				}
				if len(args) < 2 {
					continue
				}
				if exe := strings.ToLower(filepath.Base(strings.ReplaceAll(args[0], `\`, "/"))); exe == "kura-agent" || exe == "kura-agent.exe" {
					out = append(out, args[1:])
				}
			}
		}
	}
	return out
}

func TestAgentCommandsAccepted(t *testing.T) {
	cli := loadAgentCLI(t)
	if cli.rulesSHA != restoreRulesSHA {
		t.Fatalf("règles de restore changées dans cette série de kura-agent : recopier le switch de runRestore dans checkRestore, puis restoreRulesSHA = %q", cli.rulesSHA)
	}
	b := store.Bucket{Name: "acme-srv01", Region: "eu-central-1", Poste: "SRV01"}
	cases := map[string]Input{
		"windows":        input(t, store.PlatformWindows, windowsConfig(b, newAgeKey(t).Recipient().String())),
		"linux":          input(t, store.PlatformLinuxAMD64, linuxConfig(b)),
		"windows-seul":   input(t, store.PlatformWindows, poste.TemplateFor(b, store.PlatformWindows)),
		"linux-arm-seul": input(t, store.PlatformLinuxARM64, poste.TemplateFor(b, store.PlatformLinuxARM64)),
	}
	for name, in := range cases {
		for _, l := range []Lang{FR, EN} {
			in.Lang = l
			d, err := Build(in)
			if err != nil {
				t.Fatal(err)
			}
			cmds := agentCommands(d)
			if len(cmds) < 5 {
				t.Fatalf("%s %s : %d commandes kura-agent seulement", name, l, len(cmds))
			}
			for _, args := range cmds {
				var why string
				switch args[0] {
				case "restore":
					why = cli.checkRestore(args[1:])
				case "import":
					why = cli.checkImport(args[1:])
				default:
					why = "sous-commande inattendue"
				}
				if why != "" {
					t.Errorf("%s %s : kura-agent %s refusée : %s", name, l, strings.Join(args, " "), why)
				}
			}
		}
	}
	// Le contrôle refuse bien ce que kura-agent refuse.
	for args, want := range map[string]string{
		"restore D:/x --versions --to E:/r":  "--versions n'écrit rien",
		"restore --all D:/x --to E:/r":       "--all ou un chemin",
		"restore D:/x":                       "destination manquante",
		"restore D:/x --at hier --to E:/r":   "date illisible",
		"import paquet.kura --config c.yaml": "usage",
		"restore D:/x --inconnue --to E:/r":  "options",
	} {
		a := split(args)
		got := cli.checkRestore(a[1:])
		if a[0] == "import" {
			got = cli.checkImport(a[1:])
		}
		if !strings.Contains(got, want) {
			t.Errorf("%s : %q, attendu %q", args, got, want)
		}
	}
}

package fiche

import (
	"fmt"
	"strings"
)

// Markdown : le document en Markdown (CommonMark avec tableaux), pour la documentation
// du client. Même contenu que la page HTML.
func (d Doc) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", mdInline(d.Title))
	if d.Subtitle != "" {
		fmt.Fprintf(&b, "%s\n\n", mdInline(d.Subtitle))
	}
	for _, w := range d.Banners {
		fmt.Fprintf(&b, "> **%s** %s\n\n", d.Lang.pick("Attention :", "Warning:"), mdInline(w))
	}
	if len(d.Meta) > 0 {
		rows := make([][]string, len(d.Meta))
		for i, m := range d.Meta {
			rows[i] = []string{m.Label, m.Value}
		}
		mdTable(&b, []string{"", ""}, rows)
	}
	for _, s := range d.Sections {
		fmt.Fprintf(&b, "## %s\n\n", mdInline(s.Title))
		for _, bl := range s.Blocks {
			switch bl.Kind {
			case Para:
				fmt.Fprintf(&b, "%s\n\n", mdInline(bl.Text))
			case Warn:
				fmt.Fprintf(&b, "> **%s** %s\n\n", d.Lang.pick("Attention :", "Warning:"), mdInline(bl.Text))
			case List:
				for _, it := range bl.Items {
					fmt.Fprintf(&b, "- %s\n", mdInline(it))
				}
				b.WriteString("\n")
			case Steps:
				for i, it := range bl.Items {
					fmt.Fprintf(&b, "%d. %s\n", i+1, mdInline(it))
				}
				b.WriteString("\n")
			case Table:
				mdTable(&b, bl.Head, bl.Rows)
			case Code:
				if bl.Text != "" {
					fmt.Fprintf(&b, "%s\n\n", mdInline(bl.Text))
				}
				fence := "```"
				for strings.Contains(strings.Join(bl.Lines, "\n"), fence) {
					fence += "`"
				}
				fmt.Fprintf(&b, "%s\n%s\n%s\n\n", fence, strings.Join(bl.Lines, "\n"), fence)
			}
		}
	}
	if d.Footer != "" {
		fmt.Fprintf(&b, "---\n\n%s\n", mdInline(d.Footer))
	}
	return b.String()
}

func mdTable(b *strings.Builder, head []string, rows [][]string) {
	cell := func(s string) string {
		return strings.ReplaceAll(strings.ReplaceAll(mdInline(s), "|", `\|`), "\n", "<br>")
	}
	cols := len(head)
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	line := func(cells []string) {
		b.WriteString("|")
		for i := 0; i < cols; i++ {
			v := ""
			if i < len(cells) {
				v = cell(cells[i])
			}
			b.WriteString(" " + v + " |")
		}
		b.WriteString("\n")
	}
	line(head)
	b.WriteString("|" + strings.Repeat(" --- |", cols) + "\n")
	for _, r := range rows {
		line(r)
	}
	b.WriteString("\n")
}

// mdInline : texte libre (champs saisis, chemins) sans mise en forme Markdown ni HTML
// involontaire : les caractères actifs sont échappés.
func mdInline(s string) string {
	r := strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`,
		"<", "&lt;", ">", "&gt;", "#", `\#`)
	return r.Replace(s)
}

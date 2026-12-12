package redmine

import (
	"encoding/json"
	"fmt"
	"strings"
)

// The answers are laid out for the human's review as isotty-redmine prints
// them in the VM, from what the filter let through.

// field is the value as Python prints it, or missing when there is none.
func field(v map[string]any, key, missing string) string {
	switch x := v[key].(type) {
	case nil:
		return missing
	case string:
		return x
	case float64:
		return fmt.Sprint(int64(x))
	default:
		return fmt.Sprint(x)
	}
}

func nameOf(v map[string]any, key string) string {
	if inner, ok := v[key].(map[string]any); ok {
		return field(inner, "name", "-")
	}
	return "-"
}

func items(v map[string]any, key string) []map[string]any {
	var out []map[string]any
	list, _ := v[key].([]any)
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func displayAttachments(b *strings.Builder, attachments []map[string]any) {
	if len(attachments) == 0 {
		return
	}
	b.WriteString("\n## Attachments\n\n")
	for _, a := range attachments {
		fmt.Fprintf(b, "- %s: %s (%s, %s bytes)\n", field(a, "id", "-"), field(a, "filename", "-"), field(a, "content_type", "?"), field(a, "filesize", "0"))
	}
}

func displayIssues(answer map[string]any) string {
	var b strings.Builder
	b.WriteString("| # | tracker | status | priority | subject | assigned |\n|---|---|---|---|---|---|\n")
	for _, issue := range items(answer, "issues") {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n", field(issue, "id", "-"), nameOf(issue, "tracker"), nameOf(issue, "status"),
			nameOf(issue, "priority"), strings.ReplaceAll(field(issue, "subject", ""), "|", `\|`), nameOf(issue, "assigned_to"))
	}
	return b.String()
}

func displayIssue(answer map[string]any) string {
	issue, _ := answer["issue"].(map[string]any)
	var b strings.Builder
	fmt.Fprintf(&b, "# #%s %s\n\n", field(issue, "id", "-"), field(issue, "subject", ""))
	for _, row := range [][2]string{
		{"project", nameOf(issue, "project")}, {"tracker", nameOf(issue, "tracker")}, {"status", nameOf(issue, "status")},
		{"priority", nameOf(issue, "priority")}, {"author", nameOf(issue, "author")}, {"assigned", nameOf(issue, "assigned_to")},
		{"created", field(issue, "created_on", "-")}, {"updated", field(issue, "updated_on", "-")},
	} {
		fmt.Fprintf(&b, "- %s: %s\n", row[0], row[1])
	}
	if parent, ok := issue["parent"].(map[string]any); ok {
		fmt.Fprintf(&b, "- parent: #%s\n", field(parent, "id", "-"))
	}
	if d, _ := issue["description"].(string); d != "" {
		fmt.Fprintf(&b, "\n## Description\n\n%s\n", d)
	}
	if children := items(issue, "children"); len(children) > 0 {
		b.WriteString("\n## Children\n\n")
		for _, c := range children {
			fmt.Fprintf(&b, "- #%s %s\n", field(c, "id", "-"), field(c, "subject", ""))
		}
	}
	if relations := items(issue, "relations"); len(relations) > 0 {
		b.WriteString("\n## Relations\n\n")
		for _, r := range relations {
			other := field(r, "issue_id", "-")
			if other == field(issue, "id", "-") {
				other = field(r, "issue_to_id", "-")
			}
			fmt.Fprintf(&b, "- %s #%s\n", field(r, "relation_type", "-"), other)
		}
	}
	var notes []map[string]any
	for _, j := range items(issue, "journals") {
		if n, _ := j["notes"].(string); n != "" {
			notes = append(notes, j)
		}
	}
	if len(notes) > 0 {
		b.WriteString("\n## Notes\n")
		for _, j := range notes {
			fmt.Fprintf(&b, "\n### %s on %s\n\n%s\n", nameOf(j, "user"), field(j, "created_on", "-"), field(j, "notes", ""))
		}
	}
	displayAttachments(&b, items(issue, "attachments"))
	return b.String()
}

func displayWikiIndex(answer map[string]any) string {
	var b strings.Builder
	for _, page := range items(answer, "wiki_pages") {
		fmt.Fprintf(&b, "%s\tv%s\t%s\n", field(page, "title", "-"), field(page, "version", "?"), field(page, "updated_on", "-"))
	}
	return b.String()
}

func displayWikiPage(answer map[string]any) string {
	page, _ := answer["wiki_page"].(map[string]any)
	var b strings.Builder
	fmt.Fprintf(&b, "# %s (v%s, %s, %s)\n\n%s\n", field(page, "title", "-"), field(page, "version", "?"), nameOf(page, "author"), field(page, "updated_on", "-"), field(page, "text", ""))
	displayAttachments(&b, items(page, "attachments"))
	return b.String()
}

// displayJSON is for an answer the client prints as it is.
func displayJSON(answer map[string]any) string {
	out, err := json.MarshalIndent(answer, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(out) + "\n"
}

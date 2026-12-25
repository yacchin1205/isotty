package gmail

import (
	"fmt"
	"strings"
)

// displayList lays a list out for the human's review as isotty-gmail
// prints it in the VM.
func displayList(summaries []threadSummary, next string) string {
	var b strings.Builder
	b.WriteString("Threads\n\n")
	for _, t := range summaries {
		fmt.Fprintf(&b, "%s  %s  %s  (%d)  %s\n    %s\n", t.ID, t.Date, strings.Join(t.From, ", "), t.Messages, strings.Join(t.Labels, ", "), t.Subject)
	}
	if next != "" {
		fmt.Fprintf(&b, "\nmore: page %s\n", next)
	}
	return b.String()
}

// displayThread lays a thread out for the human's review as isotty-gmail
// prints it in the VM.
func displayThread(t threadView) string {
	var b strings.Builder
	for _, m := range t.Messages {
		fmt.Fprintf(&b, "## %s\n", m.Subject)
		fmt.Fprintf(&b, "message: %s\ndate: %s\nfrom: %s\n", m.ID, m.Date, strings.Join(m.From, ", "))
		if len(m.To) > 0 {
			fmt.Fprintf(&b, "to: %s\n", strings.Join(m.To, ", "))
		}
		if len(m.Cc) > 0 {
			fmt.Fprintf(&b, "cc: %s\n", strings.Join(m.Cc, ", "))
		}
		if len(m.Labels) > 0 {
			fmt.Fprintf(&b, "labels: %s\n", strings.Join(m.Labels, ", "))
		}
		for _, a := range m.Attachments {
			fmt.Fprintf(&b, "attachment: part %s  %s  %d bytes  %s\n", a.Part, a.MimeType, a.Size, a.Filename)
		}
		fmt.Fprintf(&b, "\n%s\n\n", m.Body)
	}
	return b.String()
}

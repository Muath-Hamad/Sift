package web

import (
	"net/http"
	"strconv"
	"strings"
)

// findResponse is what the command palette lists as you type (task 11.1).
type findResponse struct {
	Submissions []foundItem `json:"submissions"`
	Signatures  []foundItem `json:"signatures"`
}

type foundItem struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	// UploadedAt is a report's, in epoch ms: the palette dates it in the
	// viewer's own zone, as the list does.
	UploadedAt int64 `json:"uploaded_at,omitempty"`
	// Severity is a parsed report's worst ("clean" when nothing fired);
	// Status is a report's parse status while it is not ready.
	Severity string `json:"severity,omitempty"`
	Status   string `json:"status,omitempty"`
	Href     string `json:"href"`
}

// findLimit is how many of each kind the palette shows.
const findLimit = 6

// apiFind answers GET /api/search?q= for the command palette: the reports
// and the signatures that match, a few of each.
func (s *Server) apiFind(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	resp := findResponse{Submissions: []foundItem{}, Signatures: []foundItem{}}
	if len([]rune(q)) < 2 {
		writeJSON(w, resp)
		return
	}
	subs, err := s.deps.DB.FindSubmissions(r.Context(), q, findLimit)
	if err != nil {
		s.apiFail(w, "Could not search the reports.", err)
		return
	}
	for _, sub := range subs {
		it := foundItem{ID: sub.ID, Title: heading(sub, s.deps.Config.AppName), UploadedAt: sub.UploadedAt, Href: "/submissions/" + sub.ID}
		if sub.UserMessage != "" {
			it.Detail = "“" + clipRunes(sub.UserMessage, 60) + "”"
		}
		switch {
		case sub.ParseStatus != "ready":
			it.Status = sub.ParseStatus
		case sub.WorstSeverity != "":
			it.Severity = sub.WorstSeverity
		default:
			it.Severity = "clean"
		}
		resp.Submissions = append(resp.Submissions, it)
	}
	// a query FTS cannot parse finds no signatures; the reports still answer
	sigs, _ := s.deps.DB.FindSignatures(r.Context(), q, findLimit)
	for _, st := range sigs {
		id := strconv.FormatInt(st.ID, 10)
		detail := st.Level
		if st.Tag != "" {
			detail += " · " + st.Tag
		}
		detail += " · " + strconv.FormatInt(st.Files, 10) + " " + pluralize(int(st.Files), "report", "reports")
		resp.Signatures = append(resp.Signatures, foundItem{ID: id, Title: sigName(st), Detail: detail, Href: "/signatures/" + id + "?range=all"})
	}
	writeJSON(w, resp)
}

func clipRunes(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	approvepage "errata-agent/approve"
	"errata-agent/internal/core"
	"errata-agent/internal/store"
	"errata-agent/internal/vault"
)

func (s *Server) vaultPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(approvepage.VaultHTML))
}

func (s *Server) listVault(*http.Request) (any, error) {
	views, err := s.held().List()
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": views, "shapes": vault.Shapes}, nil
}

type vaultItemBody struct {
	Kind   string            `json:"kind"`
	Name   string            `json:"name"`
	Fields map[string]string `json:"fields"`
}

func (s *Server) addVaultItem(r *http.Request) (any, error) {
	var body vaultItemBody
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	return s.held().Put(body.Kind, body.Name, body.Fields)
}

func (s *Server) deleteVaultItem(r *http.Request) (any, error) {
	return s.held().Forget(r.PathValue("id"))
}

func (s *Server) vaultStatus() map[string]any {
	return map[string]any{"items": s.held().Counts()}
}

func (s *Server) held() *vault.Vault { return s.ctx.Core.Vault }

// AskPages serves the one-time links at vault.AskPath for one Core: the page
// that asks for what a request names, and the form it posts back.
type AskPages struct{ Core *core.Core }

func (a AskPages) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+vault.AskPath+"{key}", a.ask)
	mux.HandleFunc("POST "+vault.AskPath+"{key}", a.answer)
}

func (a AskPages) held() *vault.Vault { return a.Core.Vault }

func (a AskPages) ask(w http.ResponseWriter, r *http.Request) {
	request, found := a.held().ByKey(r.PathValue("key"))
	if !found {
		writeError(w, http.StatusNotFound, "no such page")
		return
	}
	groups := []shownGroup{}
	if request.Show {
		held, err := a.held().All()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		groups = groupsOf(held, request.Kind, request.Name)
		if listed := shownIn(groups); len(listed) > 0 {
			_ = a.Core.Store.Append(vault.EventShown,
				storeIDs(request.TaskID, request.StepID), map[string]any{
					"id": request.ID, "kind": request.Kind, "name": request.Name,
					"entries": vault.Listing(listed), "stepId": request.StepID,
				})
		}
	}
	writePage(w, http.StatusOK, askHTML(request, groups))
}

const (
	CardsGroup = "Cards"

	PasswordsGroup = "Passwords"

	RestGroup = "Everything else on file"
)

type shownGroup struct {
	Title   string
	Entries []vault.View
}

func groupsOf(held []vault.View, kind, name string) []shownGroup {
	byTitle := map[string][]vault.View{}
	for _, view := range held {
		byTitle[groupFor(view)] = append(byTitle[groupFor(view)], view)
	}
	lead := ""
	for _, view := range held {
		if view.Is(kind, name) {
			lead = groupFor(view)
			byTitle[lead] = askedFirst(byTitle[lead], kind, name)
			break
		}
	}
	titles := []string{CardsGroup, PasswordsGroup, RestGroup}
	if lead != "" {
		titles = append([]string{lead}, titles...)
	}
	out, done := []shownGroup{}, map[string]bool{}
	for _, title := range titles {
		if done[title] || len(byTitle[title]) == 0 {
			continue
		}
		done[title] = true
		out = append(out, shownGroup{Title: title, Entries: byTitle[title]})
	}
	return out
}

func groupFor(view vault.View) string {
	switch view.Kind {
	case vault.KindCard:
		return CardsGroup
	case vault.KindLogin:
		return PasswordsGroup
	}
	return RestGroup
}

func askedFirst(entries []vault.View, kind, name string) []vault.View {
	out := make([]vault.View, 0, len(entries))
	rest := make([]vault.View, 0, len(entries))
	for _, view := range entries {
		if view.Is(kind, name) {
			out = append(out, view)
			continue
		}
		rest = append(rest, view)
	}
	return append(out, rest...)
}

func shownIn(groups []shownGroup) []vault.View {
	out := []vault.View{}
	for _, group := range groups {
		out = append(out, group.Entries...)
	}
	return out
}

func (a AskPages) answer(w http.ResponseWriter, r *http.Request) {

	r.Body = http.MaxBytesReader(w, r.Body, BodyLimit)
	if err := r.ParseForm(); err != nil {
		writeError(w, http.StatusBadRequest, "that form could not be read")
		return
	}
	key := r.PathValue("key")
	request, found := a.held().ByKey(key)
	if !found {
		writeError(w, http.StatusNotFound, "no such page")
		return
	}
	if r.PostFormValue(RevealField) != "" {
		a.reveal(w, r, request)
		return
	}
	values := map[string]string{}
	for _, field := range request.Fields {
		values[field] = r.PostFormValue(field)
	}
	values[vault.AlsoField] = r.PostFormValue(vault.AlsoField)
	request, given, err := a.held().Answer(key, values)
	if errors.Is(err, vault.ErrEmpty) {
		writePage(w, http.StatusBadRequest, donePage("Nothing was sent",
			"The form came back empty, so nothing was saved. The link still works — go back and fill it in."))
		return
	}
	if errors.Is(err, vault.ErrSpent) {
		writePage(w, http.StatusNotFound, donePage(
			"Already answered", "This link was answered before. Ask the agent to send another."))
		return
	}
	if err != nil {

		writePage(w, http.StatusOK, donePage(
			"That could not be saved", esc(err.Error())+". The link still works — go back and try again."))
		return
	}
	_ = a.Core.Store.Append(vault.EventFilled, storeIDs(request.TaskID, request.StepID),
		map[string]any{
			"id": request.ID, "kind": request.Kind, "name": request.Name,
			"site": request.Site, "also": request.Also, "fields": given,
			"stepId": request.StepID,
		})
	if len(given) == 0 {
		writePage(w, http.StatusOK, donePage("Nothing was sent",
			"The form came back empty, so nothing was saved."))
		return
	}
	if err := a.Core.Filled(request, given); err != nil {
		writePage(w, http.StatusOK, donePage("Saved",
			"It is on file. "+esc(err.Error())))
		return
	}
	writePage(w, http.StatusOK, donePage("Thanks — sent",
		"The agent has it and is going on from where it stopped. You can close this."))
}

// RevealField is the form field that asks an ask page for its plain values. The
// page holds only masked values, so a link preview that loads it reads no
// secret.
const RevealField = "errata_reveal"

func (a AskPages) reveal(w http.ResponseWriter, r *http.Request, request *vault.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && !strings.EqualFold(site, "same-origin") {
		writeError(w, http.StatusForbidden, "the values open only on their own page")
		return
	}
	if !request.Show {
		writeError(w, http.StatusNotFound, "this page shows nothing")
		return
	}
	if !a.held().TakeReveal(request) {
		writeError(w, http.StatusGone, "this link has shown its values once; ask the agent for a new one")
		return
	}
	held, err := a.held().All()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	plain := map[string]string{}
	listed := shownIn(groupsOf(held, request.Kind, request.Name))
	for at, view := range listed {
		for which, field := range view.Fields {
			if field.Plain != "" {
				plain[cellID(at, which)] = field.Plain
			}
		}
	}
	_ = a.Core.Store.Append(vault.EventRevealed, storeIDs(request.TaskID, request.StepID),
		map[string]any{"id": request.ID, "entries": vault.Listing(listed), "stepId": request.StepID})
	writeJSON(w, http.StatusOK, plain)
}

func cellID(at, which int) string { return fmt.Sprintf("held-%d-%d", at, which) }

func writePage(w http.ResponseWriter, status int, html string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(html))
}

func askHTML(request *vault.Request, groups []shownGroup) string {
	var b strings.Builder
	b.WriteString(pageHead("errata-agent — one thing"))
	fmt.Fprintf(&b, "<h1>%s</h1>\n", esc(headline(request)))
	if request.Why != "" {
		fmt.Fprintf(&b, "<p class=\"why\">%s</p>\n", esc(request.Why))
	}
	if len(request.Fields) > 0 || request.Also != "" {
		b.WriteString("<form method=\"post\">\n")
		one := request.Kind
		if shape, known := vault.ShapeOf(request.Kind); known {
			one = shape.One
		}
		if site := store.LoginSite(request.Site); vault.IsBound(request.Kind) &&
			len(request.Fields) > 0 && site != "" {
			fmt.Fprintf(&b, "<p class=\"why\">This %s fills on <b>%s</b>.</p>\n",
				esc(one), esc(site))
		}
		if request.Also != "" {
			fmt.Fprintf(&b, "<p class=\"why\">This %s will also fill on <b>%s</b>.</p>\n"+
				"<input type=\"hidden\" name=%q value=\"yes\">\n",
				esc(one), esc(request.Also), vault.AlsoField)
		}
		for _, field := range request.Fields {
			def, known := vault.FieldOf(request.Kind, field)
			label, kind := field, "text"
			if known {
				label = def.Label
				if def.Secret {
					kind = "password"
				}
			}
			fmt.Fprintf(&b,
				"<label for=%q>%s</label>\n"+
					"<input id=%q name=%q type=%q autocomplete=\"off\" autocapitalize=\"off\" "+
					"spellcheck=\"false\">\n",
				esc(field), esc(label), esc(field), esc(field), kind)
		}
		button := "Send it"
		if len(request.Fields) == 0 {
			button = "Allow it"
		}
		fmt.Fprintf(&b, "<button type=\"submit\">%s</button>\n</form>\n", button)
	}
	b.WriteString(onFileHTML(groups, request.Kind, request.Name, false))
	for _, note := range notesFor(request) {
		fmt.Fprintf(&b, "<p class=\"note\">%s</p>\n", esc(note))
	}
	if len(request.Fields) > 0 || request.Also != "" {
		b.WriteString("<p class=\"note\">This link works once and expires " +
			"30 minutes after it was sent.</p>\n")
	} else {
		b.WriteString("<p class=\"note\">This link expires 30 minutes after it was " +
			"sent.</p>\n")
	}
	b.WriteString("</main>\n")
	if anySecret(groups) {
		b.WriteString(eyeScript)
	}
	b.WriteString("</body>\n</html>\n")
	return b.String()
}

func anySecret(groups []shownGroup) bool {
	for _, view := range shownIn(groups) {
		if len(view.Secrets()) > 0 {
			return true
		}
	}
	return false
}

// onFileHTML lists the entries masked. inline puts each plain value in the page
// for the eye button; without it the button fetches the values from the page.
func onFileHTML(groups []shownGroup, kind, name string, inline bool) string {
	if len(groups) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<p class=\"note\">%s</p>\n", esc(onFileLine(groups)))
	at := 0
	for _, group := range groups {
		fmt.Fprintf(&b, "<h2>%s</h2>\n", esc(group.Title))
		for _, view := range group.Entries {
			b.WriteString(entryHTML(view, at, view.Is(kind, name), inline))
			at++
		}
	}
	return b.String()
}

func onFileLine(groups []shownGroup) string {
	if anySecret(groups) {
		return "Everything the agent holds for you is here. Tap the eye beside a " +
			"hidden one to read it."
	}
	return "Everything the agent holds for you is here."
}

func entryHTML(view vault.View, at int, askedAbout, inline bool) string {
	var b strings.Builder
	class := "card"
	if askedAbout {
		class = "card asked"
	}
	fmt.Fprintf(&b, "<section class=%q>\n", class)
	if askedAbout {
		b.WriteString("<p class=\"what\">What you asked about</p>\n")
	}
	fmt.Fprintf(&b, "<p class=\"headline\">%s</p>\n", esc(entryTitle(view)))
	for which, field := range view.Fields {
		cell := cellID(at, which)
		fmt.Fprintf(&b, "<div class=\"held\"><span class=\"held-label\">%s</span>"+
			"<span class=\"held-value\" id=%q>%s</span>",
			esc(field.Label), esc(cell), esc(field.Value))
		if field.Plain != "" {
			what := field.Label
			if named := strings.TrimSpace(view.Name); named != "" {
				what = field.Label + " for " + named
			}
			plain := ""
			if inline {
				plain = fmt.Sprintf(" data-plain=%q", esc(field.Plain))
			}
			fmt.Fprintf(&b, "<button type=\"button\" class=\"eye\" data-cell=%q "+
				"data-masked=%q%s data-what=%q title=\"Show %s\" "+
				"aria-label=\"Show %s\">%s</button>",
				esc(cell), esc(field.Value), plain, esc(what),
				esc(what), esc(what), eyeShut)
		}
		b.WriteString("</div>\n")
	}
	b.WriteString("</section>\n")
	return b.String()
}

func entryTitle(view vault.View) string {
	if view.Kind == vault.KindCard || view.Kind == vault.KindLogin {
		return view.Line
	}
	one := view.Kind
	if shape, known := vault.ShapeOf(view.Kind); known {
		one = shape.One
	}
	if strings.HasPrefix(view.Line, one+" ") {
		return view.Line
	}
	return one + " · " + view.Line
}

const (
	eyeShut = "&#128065;"

	eyeOpen = "&#128584;"
)

const eyeScript = "<script>\n" +
	"let fetched = null;\n" +
	"async function plainOf(eye) {\n" +
	"  if (eye.dataset.plain !== undefined) return eye.dataset.plain;\n" +
	"  if (!fetched) {\n" +
	"    const res = await fetch(location.pathname, {method: \"POST\",\n" +
	"      headers: {\"Content-Type\": \"application/x-www-form-urlencoded\"},\n" +
	"      body: \"" + RevealField + "=1\"});\n" +
	"    if (!res.ok) throw new Error(\"the values did not load\");\n" +
	"    fetched = await res.json();\n" +
	"  }\n" +
	"  return fetched[eye.dataset.cell] || \"\";\n" +
	"}\n" +
	"for (const eye of document.querySelectorAll(\"button.eye\")) {\n" +
	"  eye.addEventListener(\"click\", async () => {\n" +
	"    const cell = document.getElementById(eye.dataset.cell);\n" +
	"    const shown = eye.dataset.shown === \"1\";\n" +
	"    try {\n" +
	"      cell.textContent = shown ? eye.dataset.masked : await plainOf(eye);\n" +
	"    } catch (err) {\n" +
	"      cell.textContent = err.message;\n" +
	"      return;\n" +
	"    }\n" +
	"    cell.classList.toggle(\"plain\", !shown);\n" +
	"    eye.dataset.shown = shown ? \"0\" : \"1\";\n" +
	"    eye.innerHTML = shown ? \"" + eyeShut + "\" : \"" + eyeOpen + "\";\n" +
	"    const said = (shown ? \"Show \" : \"Hide \") + eye.dataset.what;\n" +
	"    eye.title = said;\n" +
	"    eye.setAttribute(\"aria-label\", said);\n" +
	"  });\n" +
	"}\n</script>\n"

func headline(request *vault.Request) string {
	switch {
	case request.Show && request.Name == "":
		return "Everything on file"
	case request.Kind == vault.KindCard && request.Name != "":
		return "Your card ending " + request.Name
	case request.Name != "":
		return fmt.Sprintf("Your %s, %q", request.Kind, request.Name)
	}
	return "Your " + request.Kind
}

func notesFor(request *vault.Request) []string {
	out := []string{}
	for _, field := range request.Fields {
		def, known := vault.FieldOf(request.Kind, field)
		if !known || strings.TrimSpace(def.Note) == "" {
			continue
		}
		out = append(out, def.Note)
	}
	return out
}

func donePage(title, line string) string {
	return pageHead("errata-agent — "+title) +
		fmt.Sprintf("<h1>%s</h1>\n<p class=\"why\">%s</p>\n</main>\n</body>\n</html>\n",
			esc(title), line)
}

func pageHead(title string) string { return pageHeadIn(title, "28rem") }

func pageHeadWide(title string) string { return pageHeadIn(title, "34rem") }

func pageHeadIn(title, width string) string {
	return "<!doctype html>\n<html lang=\"en\">\n<head>\n" +
		"<meta charset=\"utf-8\">\n" +
		"<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n" +
		"<title>" + esc(title) + "</title>\n" +
		"<style>\n" +
		"  :root { color-scheme: light dark;\n" +
		"    --bg:#fbfbfa; --fg:#16150f; --dim:#6b6a62; --line:#dedcd3;\n" +
		"    --card:#fff; --accent:#1f5f3f; }\n" +
		"  @media (prefers-color-scheme: dark) { :root {\n" +
		"    --bg:#15150f; --fg:#eceade; --dim:#9b998e; --line:#33322a;\n" +
		"    --card:#1d1d16; --accent:#7fc79f; } }\n" +
		"  * { box-sizing:border-box; }\n" +
		"  body { margin:0; background:var(--bg); color:var(--fg);\n" +
		"    font:16px/1.5 ui-sans-serif,system-ui,sans-serif; }\n" +
		"  main { max-width:" + width + "; margin:0 auto; padding:2rem 1.25rem 4rem; }\n" +
		"  h1 { font-size:1.15rem; margin:0 0 .4rem; }\n" +
		"  p.why { color:var(--dim); margin:0 0 1.5rem; }\n" +
		"  p.note { color:var(--dim); font-size:.85rem; margin:1.2rem 0 0; }\n" +
		"  label { display:block; font-size:.8rem; color:var(--dim); margin:1rem 0 .25rem; }\n" +
		"  input { width:100%; font:inherit; color:inherit; background:var(--card);\n" +
		"    border:1px solid var(--line); border-radius:8px; padding:.7rem .6rem; }\n" +
		"  textarea { width:100%; font:inherit; color:inherit; background:var(--card);\n" +
		"    border:1px solid var(--line); border-radius:8px; padding:.7rem .6rem; }\n" +
		"  button, a.button { margin-top:1.5rem; width:100%; display:block;\n" +
		"    text-align:center; text-decoration:none; font:inherit;\n" +
		"    border:1px solid var(--accent); background:var(--accent); color:var(--bg);\n" +
		"    border-radius:8px; padding:.75rem 1rem; cursor:pointer; }\n" +
		"  button.quiet { background:transparent; color:var(--fg); border-color:var(--line); }\n" +
		"  h2 { font-size:.8rem; text-transform:uppercase; letter-spacing:.06em;\n" +
		"    color:var(--dim); margin:2rem 0 .6rem; }\n" +
		"  section.card { background:var(--card); border:1px solid var(--line);\n" +
		"    border-radius:10px; padding:.9rem 1rem 1.1rem; margin:0 0 1rem; }\n" +
		"  p.what { font-size:.8rem; color:var(--dim); margin:0 0 .4rem; }\n" +
		"  p.headline { font-size:1.05rem; font-weight:600; margin:0 0 .5rem; }\n" +
		"  p.body { margin:.4rem 0 0; }\n" +
		"  dl.facts { display:grid; grid-template-columns:auto 1fr; gap:.15rem .8rem;\n" +
		"    margin:.5rem 0 0; font-size:.92rem; }\n" +
		"  dl.facts dt { color:var(--dim); } dl.facts dd { margin:0; }\n" +
		"  ul.steps, ul.evidence { list-style:none; padding:0; margin:.5rem 0 0; }\n" +
		"  ul.steps li, ul.evidence li { margin:.35rem 0; font-size:.92rem; }\n" +
		"  span.dim { color:var(--dim); }\n" +
		"  pre { white-space:pre-wrap; word-wrap:break-word; font:inherit; margin:.4rem 0 0; }\n" +
		"  pre.answer { background:var(--card); border:1px solid var(--line);\n" +
		"    border-radius:8px; padding:.6rem .7rem; }\n" +
		"  div.row { display:flex; gap:.6rem; }\n" +
		"  div.held { display:flex; align-items:center; gap:.6rem; margin:.35rem 0;\n" +
		"    font-size:.92rem; }\n" +
		"  span.held-label { color:var(--dim); flex:0 0 9rem; }\n" +
		"  span.held-value { flex:1; word-break:break-all; }\n" +
		"  span.held-value.plain { font-family:ui-monospace,monospace; }\n" +
		"  section.card.asked { border-color:var(--accent); border-width:2px; }\n" +
		"  section.card.asked p.what { color:var(--accent); }\n" +
		"  button.eye { margin:0; width:auto; display:inline-block; flex:0 0 auto;\n" +
		"    background:transparent; color:var(--fg); border-color:var(--line);\n" +
		"    padding:.2rem .5rem; line-height:1.4; }\n" +
		"</style>\n</head>\n<body>\n<main>\n"
}

func storeIDs(taskID, stepID string) store.EventIDs {
	return store.EventIDs{TaskID: taskID, StepID: stepID}
}

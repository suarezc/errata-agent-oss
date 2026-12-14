package server

import (
	"fmt"
	"net/http"
	"strings"

	"errata-agent/internal/core"
	"errata-agent/internal/owner"
	"errata-agent/internal/store"
)

func (s *Server) ownerStatus() map[string]any {
	return map[string]any{"url": owner.URL(s.ctx.Store)}
}

func (s *Server) ownerPage(w http.ResponseWriter, r *http.Request) {
	if !s.ownerIn(w, r) {
		return
	}
	state, err := s.ctx.Core.State()
	if err != nil {
		writePage(w, http.StatusInternalServerError,
			ownerNoteAt("That could not be read", esc(err.Error()), ""))
		return
	}
	writePage(w, http.StatusOK, s.ownerHTML(state))
}

func (s *Server) ownerTaskPage(w http.ResponseWriter, r *http.Request) {
	if !s.ownerIn(w, r) {
		return
	}
	thread, err := s.ctx.Core.Thread(r.PathValue("id"))
	if err != nil {

		writePage(w, http.StatusNotFound,
			ownerNote("No such task", "There is nothing here under that name."))
		return
	}
	writePage(w, http.StatusOK, s.taskHTML(thread))
}

func (s *Server) ownerArtifactFile(w http.ResponseWriter, r *http.Request) {
	if !s.ownerIn(w, r) {
		return
	}
	s.artifactFile(w, r)
}

func (s *Server) ownerAnswer(w http.ResponseWriter, r *http.Request) {
	if !s.ownerIn(w, r) || !readForm(w, r) {
		return
	}
	taskID := r.PathValue("id")
	answer := strings.TrimSpace(r.PostFormValue("answer"))
	if answer == "" {
		s.ownerBack(w, r, taskID, "Nothing was sent",
			"The box was empty, so nothing was recorded.")
		return
	}
	under := core.Under{TaskID: taskID}

	_, err := s.ctx.Core.InboundFrom(r.Context(), core.ViaOwnerPage, answer, under)
	if err != nil {
		s.ownerBack(w, r, taskID, "That did not go through", esc(err.Error()))
		return
	}

	writePage(w, http.StatusOK, ownerNoteAt("Read", "", ownerWhere(r, taskID)))
}

func (s *Server) ownerCancel(w http.ResponseWriter, r *http.Request) {
	if !s.ownerIn(w, r) || !readForm(w, r) {
		return
	}
	taskID := r.PathValue("id")
	if _, err := s.ctx.Core.CancelVia(taskID, core.ViaOwnerPage); err != nil {
		s.ownerBack(w, r, taskID, "That could not be cancelled", esc(err.Error()))
		return
	}
	s.ownerRedirect(w, r, taskID)
}

func readForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, BodyLimit)
	if err := r.ParseForm(); err != nil {
		writePage(w, http.StatusBadRequest,
			ownerNoteAt("That form could not be read", "Try again from the page.", ""))
		return false
	}
	return true
}

func (s *Server) ownerRedirect(w http.ResponseWriter, r *http.Request, taskID string) {
	http.Redirect(w, r, ownerWhere(r, taskID), http.StatusSeeOther)
}

func ownerWhere(r *http.Request, taskID string) string {
	if r.PostFormValue("back") == "task" && taskID != "" {
		return owner.Under + "tasks/" + taskID
	}
	return owner.Path
}

func (s *Server) ownerBack(w http.ResponseWriter, r *http.Request, taskID, title, line string) {
	writePage(w, http.StatusOK, ownerNoteAt(title, line, ownerWhere(r, taskID)))
}

func (s *Server) ownerHTML(state core.State) string {
	var b strings.Builder
	b.WriteString(pageHeadWide("errata-agent — your page"))
	b.WriteString(signedInNav)
	b.WriteString("<h1>Your page</h1>\n")
	b.WriteString("<p class=\"why\">What the agent owes you, everything it has " +
		"running, and what it has finished.</p>\n")
	fmt.Fprintf(&b, "<p class=\"why\"><a href=\"%s\">Vault</a> — the cards and "+
		"passwords it types for you.</p>\n", esc(owner.Path+owner.VaultPart))

	b.WriteString("<h2>Owed</h2>\n")
	owedHTML(&b, state)

	b.WriteString("<h2>Running</h2>\n")
	s.runningHTML(&b, state)

	b.WriteString("<h2>Recent</h2>\n")
	recentHTML(&b, state)

	b.WriteString("</main>\n</body>\n</html>\n")
	return b.String()
}

const signedInNav = "<p class=\"why\"><a href=\"/\">Approve</a> · " +
	"<a href=\"/vault.html\">Vault</a> · <a href=\"/metrics.html\">Metrics</a> · " +
	"<a href=\"/graph.html\">Graph</a></p>\n"

func owedHTML(b *strings.Builder, state core.State) {
	if len(state.Ledger) == 0 {
		b.WriteString("<p class=\"why\">Nothing is owed.</p>\n")
		return
	}
	for _, entry := range state.Ledger {
		b.WriteString("<section class=\"card\">\n")
		fmt.Fprintf(b, "<p class=\"what\">%s</p>\n",
			esc(clip(oneLine(entry.Title), core.HandleChars)))
		note := string(entry.Status)
		if carrier := strings.TrimSpace(entry.Carrier); carrier != "" {
			note += " · " + carrier
		}
		fmt.Fprintf(b, "<p class=\"note\">%s</p>\n", esc(note))

		if span := strings.TrimSpace(entry.TaskID); span != "" {
			fmt.Fprintf(b, "<p class=\"note\"><a href=\"%s/tasks/%s\">%s</a></p>\n",
				esc(owner.Path), esc(span), esc(spanLine(state, span)))
		}
		b.WriteString("</section>\n")
	}
}

func spanLine(state core.State, id string) string {
	for _, task := range state.Tasks {
		if task.ID == id {
			return asked(task.Goal)
		}
	}
	for _, closed := range state.Recent {
		if closed.ID == id {
			return asked(closed.Goal)
		}
	}
	return id
}

func sayBoxHTML(b *strings.Builder, taskID, back string) {
	fmt.Fprintf(b, "<form method=\"post\" action=\"%s/tasks/%s/answer\">\n",
		esc(owner.Path), esc(taskID))
	backField(b, back)
	b.WriteString("<textarea name=\"answer\" rows=\"3\" " +
		"autocapitalize=\"sentences\" spellcheck=\"true\"></textarea>\n")
	b.WriteString("<button type=\"submit\">Send</button>\n</form>\n")
}

func (s *Server) runningHTML(b *strings.Builder, state core.State) {
	if len(state.Tasks) == 0 {
		b.WriteString("<p class=\"why\">Nothing is running.</p>\n")
		return
	}
	for _, task := range state.Tasks {
		b.WriteString("<section class=\"card\">\n")
		fmt.Fprintf(b, "<p class=\"what\"><a href=\"%s/tasks/%s\">%s</a></p>\n",
			esc(owner.Path), esc(task.ID), esc(s.taskLine(task)))
		fmt.Fprintf(b, "<p class=\"note\">%s</p>\n", esc(task.Status))
		stepsHTML(b, task.Steps)
		sayBoxHTML(b, task.ID, "")
		fmt.Fprintf(b, "<form method=\"post\" action=\"%s/tasks/%s/cancel\">\n"+
			"<button type=\"submit\" class=\"quiet\">Cancel this</button>\n</form>\n",
			esc(owner.Path), esc(task.ID))
		b.WriteString("</section>\n")
	}
}

func (s *Server) taskLine(task core.TaskState) string {
	return asked(task.Goal)
}

func stepsHTML(b *strings.Builder, steps []core.StepState) {
	if len(steps) == 0 {
		return
	}
	b.WriteString("<ul class=\"steps\">\n")
	for _, step := range steps {
		fmt.Fprintf(b, "<li><span class=\"dim\">%s</span> %s", esc(step.Status), esc(step.Title))
		if step.Progress != nil && !step.Progress.Empty() {
			if line := step.Progress.Line(step.Kind); line != "" {
				fmt.Fprintf(b, "<br><span class=\"dim\">%s</span>", esc(line))
			}
		} else if summary := strings.TrimSpace(step.Summary); summary != "" {
			fmt.Fprintf(b, "<br><span class=\"dim\">%s</span>", esc(summary))
		}
		b.WriteString("</li>\n")
	}
	b.WriteString("</ul>\n")
}

func recentHTML(b *strings.Builder, state core.State) {
	if len(state.Recent) == 0 {
		b.WriteString("<p class=\"why\">Nothing has finished yet.</p>\n")
		return
	}

	for i := len(state.Recent) - 1; i >= 0; i-- {
		closed := state.Recent[i]
		b.WriteString("<section class=\"card\">\n")
		fmt.Fprintf(b, "<p class=\"what\"><a href=\"%s/tasks/%s\">%s</a></p>\n",
			esc(owner.Path), esc(closed.ID), esc(asked(closed.Goal)))
		if answer := strings.TrimSpace(closed.Answer); answer != "" {
			fmt.Fprintf(b, "<pre class=\"answer\">%s</pre>\n", esc(answer))
		}
		b.WriteString("</section>\n")
	}
}

func asked(goal string) string {
	return clip(oneLine(goalAsAsked(goal)), core.HandleChars)
}

func clip(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n || n <= 1 {
		return text
	}
	return string(runes[:n-1]) + "…"
}

func (s *Server) taskHTML(thread core.Thread) string {
	task := thread.Task
	var b strings.Builder
	b.WriteString(pageHeadWide("errata-agent — " + task.ID))
	fmt.Fprintf(&b, "<p class=\"what\"><a href=\"%s\">← Your page</a></p>\n",
		esc(owner.Path))
	fmt.Fprintf(&b, "<h1>%s</h1>\n", esc(oneLine(goalAsAsked(task.Goal))))
	fmt.Fprintf(&b, "<p class=\"why\">%s</p>\n", esc(string(task.Status)))

	if amendments, err := s.ctx.Store.AmendmentsAfter(task.ID, 0); err == nil &&
		len(amendments) > 0 {
		b.WriteString("<h2>Since then</h2>\n<ul class=\"steps\">\n")
		for _, amendment := range amendments {
			fmt.Fprintf(&b, "<li><span class=\"dim\">%s</span> %s</li>\n",
				esc(amendment.When), esc(amendment.Change))
		}
		b.WriteString("</ul>\n")
	}

	state, _ := s.ctx.Core.State()
	live, running := state.Task(task.ID)

	b.WriteString("<h2>Steps</h2>\n")

	if running && len(live.Steps) > 0 {
		stepsHTML(&b, live.Steps)
	} else {
		threadStepsHTML(&b, thread.Steps)
	}

	if answer, err := core.Answer(s.ctx.Store, task.ID); err == nil &&
		strings.TrimSpace(answer) != "" && task.Status != store.TaskOpen {
		b.WriteString("<h2>Answer</h2>\n")
		fmt.Fprintf(&b, "<pre class=\"answer\">%s</pre>\n", esc(strings.TrimSpace(answer)))
	}

	b.WriteString("<h2>What it made</h2>\n")
	s.artifactsHTML(&b, thread.Artifacts)

	if task.Status == store.TaskOpen {
		b.WriteString("<h2>Say something</h2>\n")
		sayBoxHTML(&b, task.ID, "task")
		fmt.Fprintf(&b, "<form method=\"post\" action=\"%s/tasks/%s/cancel\">\n"+
			"<input type=\"hidden\" name=\"back\" value=\"task\">\n"+
			"<button type=\"submit\" class=\"quiet\">Cancel this</button>\n</form>\n",
			esc(owner.Path), esc(task.ID))
	}
	b.WriteString("</main>\n</body>\n</html>\n")
	return b.String()
}

func threadStepsHTML(b *strings.Builder, steps []store.Step) {
	if len(steps) == 0 {
		b.WriteString("<p class=\"why\">Nothing is planned yet.</p>\n")
		return
	}
	b.WriteString("<ul class=\"steps\">\n")
	for _, step := range steps {
		fmt.Fprintf(b, "<li><span class=\"dim\">%s</span> %s", esc(string(step.Status)),
			esc(step.Title))
		if summary := strings.TrimSpace(step.Summary); summary != "" {
			fmt.Fprintf(b, "<br><span class=\"dim\">%s</span>", esc(oneLine(summary)))
		}
		b.WriteString("</li>\n")
	}
	b.WriteString("</ul>\n")
}

func (s *Server) artifactsHTML(b *strings.Builder, artifacts []store.Artifact) {
	shown := 0
	for _, artifact := range artifacts {
		switch artifact.Kind {

		case store.KindReport, store.KindAnswer, store.KindQuestion, store.KindProposal:
			continue
		}
		if shown == 0 {
			b.WriteString("<ul class=\"evidence\">\n")
		}
		shown++
		title := strings.TrimSpace(artifact.Title)
		if title == "" {
			title = artifact.ID
		}
		if path, _ := artifact.Meta["path"].(string); strings.TrimSpace(path) != "" {
			fmt.Fprintf(b, "<li><a href=\"%s/artifacts/%s/file\">%s</a> "+
				"<span class=\"dim\">%s</span></li>\n",
				esc(owner.Path), esc(artifact.ID), esc(title), esc(string(artifact.Kind)))
			continue
		}
		fmt.Fprintf(b, "<li><details><summary>%s <span class=\"dim\">%s</span></summary>"+
			"<pre>%s</pre></details></li>\n",
			esc(title), esc(string(artifact.Kind)), esc(artifact.Body))
	}
	if shown == 0 {
		b.WriteString("<p class=\"why\">Nothing yet.</p>\n")
		return
	}
	b.WriteString("</ul>\n")
}

func goalAsAsked(goal string) string {
	if cut := strings.Index(goal, "\n\nAmended "); cut >= 0 {
		goal = goal[:cut]
	}
	return strings.TrimSpace(goal)
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func backField(b *strings.Builder, back string) {
	if back == "task" {
		b.WriteString("<input type=\"hidden\" name=\"back\" value=\"task\">\n")
	}
}

func ownerNote(title, line string) string { return ownerNoteAt(title, line, owner.Path) }

func ownerNoteAt(title, line, back string) string {
	page := pageHeadWide("errata-agent — "+title) +
		fmt.Sprintf("<h1>%s</h1>\n<p class=\"why\">%s</p>\n", esc(title), line)
	if back != "" {
		page += fmt.Sprintf("<p><a href=\"%s\">← Back</a></p>\n", esc(back))
	}
	return page + "</main>\n</body>\n</html>\n"
}

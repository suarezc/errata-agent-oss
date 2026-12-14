package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const (
	twilioSID   = "AC00000000000000000000000000000009"
	twilioToken = "fedcba9876543210fedcba9876543210"
	ownerPhone  = "+1 555 010 1234"
	ownerFrom   = "whatsapp:+15550101234"
	publicURL   = "https://tunnel.example"
)

type texts struct {
	server *httptest.Server
	mu     sync.Mutex
	bodies []string
	media  []string
}

func (x *texts) said() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return append([]string(nil), x.bodies...)
}

func (x *texts) showed() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := []string{}
	for _, address := range x.media {
		if strings.TrimSpace(address) != "" {
			out = append(out, address)
		}
	}
	return out
}

func (x *texts) saidSomethingLike(t *testing.T, want string) string {
	t.Helper()
	for _, body := range x.said() {
		if strings.Contains(body, want) {
			return body
		}
	}
	t.Fatalf("nothing sent contains %q: %q", want, x.said())
	return ""
}

const workerMarker = "You are errata-agent"

var nothingToDo = model.MockRule{When: workerMarker, Reply: "Nothing to do here."}

func phone(t *testing.T, rules ...model.MockRule) (*client, *texts) {
	t.Helper()
	return wired(t, &whatsapp.Channel{
		AccountSID: twilioSID, AuthToken: twilioToken, PublicURL: publicURL,
	}, rules...)
}

func unprovisioned(t *testing.T, rules ...model.MockRule) (*client, *texts) {
	t.Helper()
	return wired(t, &whatsapp.Channel{}, rules...)
}

func wired(t *testing.T, channel *whatsapp.Channel, rules ...model.MockRule) (*client, *texts) {
	t.Helper()
	c := newClient(t, append(rules, nothingToDo,
		model.MockRule{Reply: "there is no plan in this reply"})...)
	return c, reachable(t, c, channel)
}

func reachable(t *testing.T, c *client, channel *whatsapp.Channel) *texts {
	t.Helper()
	fake := &texts{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		fake.mu.Lock()
		fake.bodies = append(fake.bodies, r.PostForm.Get("Body"))
		fake.media = append(fake.media, r.PostForm.Get("MediaUrl"))
		fake.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"sid":"SM0001"}`))
	}))
	t.Cleanup(fake.server.Close)

	number := ownerPhone
	if _, _, err := c.store.UpdateOwner(store.OwnerUpdate{Phone: &number}); err != nil {
		t.Fatal(err)
	}
	channel.APIURL = fake.server.URL
	channel.Store = c.store
	c.server.Context().WhatsApp = channel
	c.core.Reach(channel)
	return fake
}

func (c *client) text(from, body, sid string) *httptest.ResponseRecorder {
	c.t.Helper()
	form := url.Values{
		"From": {from}, "To": {whatsapp.DefaultFrom}, "Body": {body},
		"MessageSid": {sid}, "NumMedia": {"0"},
	}
	return c.postForm(form, whatsapp.Signature(twilioToken, publicURL+whatsapp.Path, form))
}

func (c *client) postForm(form url.Values, signature string) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest(http.MethodPost, whatsapp.Path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if signature != "" {
		req.Header.Set(whatsapp.SignatureHeader, signature)
	}
	rec := httptest.NewRecorder()
	c.server.ServeHTTP(rec, req)
	return rec
}

func (c *client) channelEvents(t *testing.T, eventType string) []map[string]any {
	t.Helper()
	all, err := c.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	out := []map[string]any{}
	for _, event := range all {
		if event.Type != eventType {
			continue
		}
		payload := map[string]any{}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		out = append(out, payload)
	}
	return out
}

func asJSON(t *testing.T, payload map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestATextedAskTheStepAnswersIsATaskThatCloses(t *testing.T) {
	const page = "https://www.metmuseum.org/visit"
	const ask = "what time does the Met open on Sunday?"
	c := newClient(t,

		telling(workerMarker,
			"The Met opens at 10am on Sunday and closes at 5pm. "+page)[0],
		telling(workerMarker,
			"The Met opens at 10am on Sunday and closes at 5pm. "+page)[1])
	fake := reachable(t, c, &whatsapp.Channel{
		AccountSID: twilioSID, AuthToken: twilioToken, PublicURL: publicURL,
	})

	if rec := c.text(ownerFrom, ask, "SM20"); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()

	tasks, err := c.store.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].Goal != ask {
		t.Fatalf("tasks = %+v", tasks)
	}
	task := tasks[0]

	if inbound := c.channelEvents(t, whatsapp.EventInbound); len(inbound) != 1 ||
		inbound[0]["kind"] != core.InboundLoop || inbound[0]["text"] != ask {
		t.Fatalf("the inbound event = %+v", inbound)
	}
	c.waitFor(task.ID, "the task to close on the step's answer", closed)
	c.core.Wait()

	steps, err := c.store.ListSteps(task.ID)
	if err != nil {
		t.Fatal(err)
	}

	if len(steps) != 1 {
		t.Fatalf("steps = %+v — the check planned something already answered", steps)
	}

	for _, turn := range c.turns("/tasks/" + task.ID + "/turns") {
		if turn.Kind != turnlog.KindModel || turn.Seat != turnlog.SeatWriter {
			continue
		}

		if strings.Contains(turn.Prompt, "Rewrite the notes") {
			continue
		}
		t.Errorf("a turn was paid over the ask the step already answered: %q", turn.Prompt)
	}

	said := c.channelEvents(t, whatsapp.EventOutbound)
	if len(said) != 1 || said[0]["kind"] != whatsapp.KindMessage ||
		said[0]["taskId"] != task.ID {
		t.Fatalf("outbound = %+v", said)
	}
	answered := fake.saidSomethingLike(t, "opens at 10am on Sunday")
	if !strings.Contains(answered, page) {
		t.Errorf("the answer went out without the link it stands on: %q", answered)
	}

	stored, err := core.Answer(c.store, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stored, "opens at 10am on Sunday") ||
		!strings.Contains(stored, page) {
		t.Errorf("the stored answer = %q", stored)
	}
}

func TestACancellationFromThePageComposesNothing(t *testing.T) {
	c, fake := phone(t)
	talked, err := c.store.CreateTask("get two seats for the Attic on Thursday",
		store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	c.server.Context().WhatsApp.Say(notify.Message(talked.ID,
		"What is the code Google just sent you?"))
	quiet, err := c.store.CreateTask("order more FW-220", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{talked.ID, quiet.ID} {
		if _, err := c.core.Cancel(id); err != nil {
			t.Fatal(err)
		}
	}
	c.core.Wait()

	said := c.channelEvents(t, whatsapp.EventOutbound)
	if len(said) != 1 || said[0]["kind"] != whatsapp.KindMessage {
		t.Fatalf("outbound = %+v — the harness composed a cancellation", said)
	}
	for _, body := range fake.said() {
		if strings.Contains(body, "Cancelled:") ||
			strings.Contains(body, "Nothing more is needed from you") {
			t.Errorf("a cancellation was composed in Go: %q", body)
		}
	}
}

func TestAMomentAboutATaskTheThreadNeverNamedStillGoesOut(t *testing.T) {
	c, fake := phone(t)
	task, err := c.store.CreateTask("order more FW-220", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	c.server.Context().WhatsApp.Say(notify.Moment{
		Kind: whatsapp.KindCancelled, TaskID: task.ID,
		Goal: task.Goal, Body: "I have stopped ordering the FW-220.",
	})
	if said := c.channelEvents(t, whatsapp.EventOutbound); len(said) != 1 ||
		said[0]["taskId"] != task.ID {
		t.Fatalf("outbound = %+v", said)
	}
	fake.saidSomethingLike(t, "I have stopped ordering the FW-220.")
}

func TestTheSameMessageIsOnlyReadOnce(t *testing.T) {
	c, _ := phone(t)
	first := c.text(ownerFrom, "order more FW-220", "SM5")
	second := c.text(ownerFrom, "order more FW-220", "SM5")
	if first.Code != http.StatusNoContent || second.Code != http.StatusNoContent {
		t.Fatalf("codes = %d, %d", first.Code, second.Code)
	}
	c.core.Wait()
	tasks, err := c.store.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 {
		t.Fatalf("tasks = %d — a retry became a second task", len(tasks))
	}
}

func TestAnUnsignedOrMissignedMessageIsRefused(t *testing.T) {
	c, fake := phone(t)
	form := url.Values{"From": {ownerFrom}, "Body": {"cancel everything"}, "MessageSid": {"SM6"}}
	good := whatsapp.Signature(twilioToken, publicURL+whatsapp.Path, form)
	off := []byte(good)
	off[0] ^= 1

	for _, signature := range []string{"", string(off), whatsapp.Signature("another-token", publicURL+whatsapp.Path, form)} {
		if rec := c.postForm(form, signature); rec.Code != http.StatusForbidden {
			t.Fatalf("POST with %q = %d", signature, rec.Code)
		}
	}
	if tasks, err := c.store.ListTasks(); err != nil || len(tasks) != 0 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	refused := c.channelEvents(t, whatsapp.EventRefused)
	if len(refused) != 3 {
		t.Fatalf("refusals = %+v", refused)
	}
	for _, event := range refused {
		if reason, _ := event["reason"].(string); !strings.Contains(reason, "signature") {
			t.Errorf("refusal = %+v", event)
		}

		if strings.Contains(asJSON(t, event), "cancel everything") {
			t.Errorf("the refusal kept the body: %+v", event)
		}
	}
	if said := fake.said(); len(said) != 0 {
		t.Errorf("something was sent about a refused message: %q", said)
	}

	if rec := c.postForm(form, good); rec.Code != http.StatusNoContent {
		t.Fatalf("POST signed = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()
}

func TestAMessageFromSomebodyElseIsRefused(t *testing.T) {
	c, _ := phone(t)
	if rec := c.text("whatsapp:+15550109999", "cancel everything", "SM7"); rec.Code != http.StatusForbidden {
		t.Fatalf("POST = %d", rec.Code)
	}
	refused := c.channelEvents(t, whatsapp.EventRefused)
	if len(refused) != 1 || refused[0]["from"] != "whatsapp:+15550109999" {
		t.Fatalf("refusals = %+v", refused)
	}
	if tasks, err := c.store.ListTasks(); err != nil || len(tasks) != 0 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
}

func TestWithoutAnAccountTheRouteIsNotThere(t *testing.T) {
	c := newClient(t)
	form := url.Values{"From": {ownerFrom}, "Body": {"hello"}, "MessageSid": {"SM8"}}
	if rec := c.postForm(form, "whatever"); rec.Code != http.StatusNotFound {
		t.Fatalf("POST = %d", rec.Code)
	}
	off := whatsAppStatusOf(t, c)
	if off["on"] != false || off["credentials"] != "none" || off["publicUrl"] != "" {
		t.Errorf("status.whatsapp = %+v", off)
	}

	on := whatsAppStatusOf(t, mustPhone(t))
	if on["on"] != true || on["credentials"] != "env" || on["publicUrl"] != publicURL {
		t.Errorf("status.whatsapp = %+v with an account", on)
	}
}

func mustPhone(t *testing.T) *client {
	t.Helper()
	c, _ := phone(t)
	return c
}

func whatsAppStatusOf(t *testing.T, c *client) map[string]any {
	t.Helper()
	var status map[string]any
	c.do(http.MethodGet, "/status", nil, http.StatusOK, &status)
	raw := asJSON(t, status)
	for _, secret := range []string{twilioSID, twilioToken} {
		if strings.Contains(raw, secret) {
			t.Fatalf("/status carries a credential: %s", raw)
		}
	}
	channel, ok := status["whatsapp"].(map[string]any)
	if !ok {
		t.Fatalf("status.whatsapp = %v", status["whatsapp"])
	}
	return channel
}

func TestTheChannelIsConfiguredWhileTheServerRuns(t *testing.T) {
	c, fake := unprovisioned(t, telling(workerMarker, "Nothing to do here.")...)

	form := url.Values{"From": {ownerFrom}, "Body": {"hello"}, "MessageSid": {"SM9"}}
	if rec := c.postForm(form, "whatever"); rec.Code != http.StatusNotFound {
		t.Fatalf("POST before the channel exists = %d", rec.Code)
	}
	if before := whatsAppStatusOf(t, c); before["on"] != false || before["credentials"] != "none" {
		t.Fatalf("status.whatsapp = %+v", before)
	}

	if _, err := c.store.SetNamedAccount(whatsapp.IntegrationTwilio, whatsapp.IntegrationTwilio, twilioSID, twilioToken); err != nil {
		t.Fatal(err)
	}

	if half := whatsAppStatusOf(t, c); half["on"] != false || half["credentials"] != "vault" {
		t.Fatalf("status.whatsapp with credentials and no address = %+v", half)
	}

	var settings map[string]any
	c.do(http.MethodPut, whatsapp.Path+"/settings",
		map[string]any{"publicUrl": publicURL + "/"}, http.StatusOK, &settings)
	if settings["on"] != true || settings["publicUrl"] != publicURL || settings["credentials"] != "vault" {
		t.Fatalf("PUT settings answered %+v", settings)
	}
	if now := whatsAppStatusOf(t, c); now["on"] != true || now["publicUrl"] != publicURL {
		t.Fatalf("status.whatsapp = %+v", now)
	}

	if rec := c.text(ownerFrom, "book me a table for four on Thursday", "SM10"); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()
	tasks, err := c.store.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 {
		t.Fatalf("tasks = %+v", tasks)
	}

	fake.saidSomethingLike(t, "Nothing to do here.")
}

func TestAPublicURLHasToBeAnHTTPSAddress(t *testing.T) {
	c, _ := unprovisioned(t)
	for _, given := range []string{"", "tunnel.example", "http://tunnel.example", "https://"} {
		message := c.errorFrom(http.MethodPut, whatsapp.Path+"/settings",
			map[string]any{"publicUrl": given}, http.StatusBadRequest)
		if !strings.Contains(message, "https://") {
			t.Errorf("PUT %q said %q", given, message)
		}
	}
	if stored, found, err := c.store.Setting(whatsapp.SettingPublicURL); err != nil || found {
		t.Errorf("a refused address was stored: %q, %v, %v", stored, found, err)
	}
}

func TestTheEnvironmentWinsOverWhatIsStored(t *testing.T) {
	c, _ := phone(t)
	const otherSID, otherToken = "AC00000000000000000000000000000099", "99999999999999999999999999999999"
	if _, err := c.store.SetNamedAccount(whatsapp.IntegrationTwilio, whatsapp.IntegrationTwilio, otherSID, otherToken); err != nil {
		t.Fatal(err)
	}
	if err := c.store.SetSetting(whatsapp.SettingPublicURL, "https://stored.example"); err != nil {
		t.Fatal(err)
	}

	status := whatsAppStatusOf(t, c)
	if status["credentials"] != "env" || status["publicUrl"] != publicURL {
		t.Fatalf("status.whatsapp = %+v", status)
	}

	form := url.Values{"From": {ownerFrom}, "Body": {"cancel everything"}, "MessageSid": {"SM11"}}
	stored := whatsapp.Signature(otherToken, "https://stored.example"+whatsapp.Path, form)
	if rec := c.postForm(form, stored); rec.Code != http.StatusForbidden {
		t.Fatalf("POST signed with the stored credential = %d", rec.Code)
	}

	if rec := c.text(ownerFrom, "book me a table", "SM12"); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()
}

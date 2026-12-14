package boxfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
)

func read(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", name))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return string(body)
}

func TestTheImageBakesInNothingAboutAnybody(t *testing.T) {
	box := read(t, "Dockerfile")

	for _, never := range []string{
		"ERRATA_AGENT_TOKEN=", "ERRATA_AGENT_PUBLIC_URL=", "ERRATA_AGENT_CODEX_OAUTH=",
		"TWILIO_", "KERNEL_API_KEY",
	} {
		if strings.Contains(box, never) {
			t.Errorf("the image bakes in %q", never)
		}
	}

	if !strings.Contains(box, `VOLUME ["/data"]`) {
		t.Error("the Dockerfile does not declare /data as a volume")
	}
	if !strings.Contains(box, "ERRATA_AGENT_DATA=/data") {
		t.Error("the image does not point the agent at /data")
	}

	if !strings.Contains(box, "USER 10001:0") {
		t.Error("the image runs as root")
	}

	if strings.Contains(box, "chown -R") || strings.Contains(box, "&& chown ") {
		t.Error("the image chowns: a build with one uid mapped cannot, and " +
			"group 0 plus chmod is what it does instead")
	}

	ignore := read(t, ".dockerignore")
	for _, want := range []string{"data/", ".env"} {
		if !strings.Contains(ignore, want) {
			t.Errorf(".dockerignore does not keep %q out of the build", want)
		}
	}
}

func TestTheImagePutsChromiumWhereTheCodeLooks(t *testing.T) {
	box := read(t, "Dockerfile")
	if !strings.Contains(box, browser.EnvPlaywrightBrowsers+"=/opt/playwright") {
		t.Errorf("the image does not set %s, which is how ChromiumPath finds it",
			browser.EnvPlaywrightBrowsers)
	}
	if !strings.Contains(box, "playwright@") || !strings.Contains(box, "install chromium") {
		t.Error("the image installs no Chromium")
	}

	for _, want := range []string{"fonts-noto-core", "fonts-liberation",
		"fonts-noto-color-emoji", "xvfb", "ca-certificates", "tzdata"} {
		if !strings.Contains(box, want) {
			t.Errorf("the image does not install %s", want)
		}
	}
}

func TestTheEntrypointStartsTheScreenAndThenTheAgent(t *testing.T) {
	script := read(t, "docker/entrypoint.sh")
	for _, want := range []string{
		"Xvfb", "-screen 0", "export DISPLAY=", "exec /app/errata-agent",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("the entrypoint does not %q", want)
		}
	}

	if !strings.Contains(script, ":100") {
		t.Errorf("the entrypoint's display is not :%d, which is where the loop looks",
			browser.FirstDisplay)
	}

	if !strings.Contains(script, "is not writable") {
		t.Error("the entrypoint does not check that the instance's volume is writable")
	}
}

func TestComposeRunsTheImageOnLoopbackWithAVolume(t *testing.T) {
	compose := read(t, "compose.yaml")
	for _, want := range []string{
		"errata-agent:latest",
		"127.0.0.1:3839:3839", "env_file: [.env]", "agent-data:/data",
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("compose.yaml does not carry %q", want)
		}
	}

	example := read(t, ".env.example")
	for _, want := range []string{"ERRATA_AGENT_TOKEN=", "ERRATA_AGENT_PUBLIC_URL="} {
		if !strings.Contains(example, want) {
			t.Errorf("the example does not name %q", want)
		}
	}
	if strings.Contains(example, "ERRATA_AGENT_TOKEN=s") {
		t.Error("the example carries a token")
	}

	for _, want := range []string{model.EnvModel, model.EnvEffort, model.EnvServiceTier} {
		if !strings.Contains(example, want) {
			t.Errorf("the example does not name %s", want)
		}
	}
}

func TestTheSmokeRunsOnTheScriptedMock(t *testing.T) {
	smoke := read(t, "docker/smoke.sh")
	if !strings.Contains(smoke, "ERRATA_AGENT_MODEL_PROVIDER="+model.ProviderMock) {
		t.Error("the smoke does not run on the mock")
	}
	for _, want := range []string{"/status", "/messages", "/tasks", "X11-unix/X100"} {
		if !strings.Contains(smoke, want) {
			t.Errorf("the smoke does not check %s", want)
		}
	}

	if !strings.Contains(smoke, "exit 1") {
		t.Error("the smoke does not fail where there is no runtime")
	}
}

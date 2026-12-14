package embed

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	EnvModel    = "ERRATA_AGENT_EMBED_MODEL"
	EnvFile     = "ERRATA_AGENT_EMBED_FILE"
	EnvServer   = "ERRATA_AGENT_LLAMA_SERVER"
	EnvThreads  = "ERRATA_AGENT_EMBED_THREADS"
	EnvParallel = "ERRATA_AGENT_EMBED_PARALLEL"
	EnvPort     = "ERRATA_AGENT_EMBED_PORT"
	EnvURL      = "ERRATA_AGENT_EMBED_URL"
	EnvKey      = "ERRATA_AGENT_EMBED_KEY"
	EnvName     = "ERRATA_AGENT_EMBED_NAME"
)

const EnvTimeout = "ERRATA_AGENT_EMBED_TIMEOUT"

// EnvTokenize set to 1 says the remote endpoint is a llama-server that answers
// /tokenize, so long passages are cut to the model's window before embedding.
const EnvTokenize = "ERRATA_AGENT_EMBED_TOKENIZE"

const ModelsDir = "models"

const LogFile = "embed.log"

const LogKeep = 16 << 20

type Setup struct {
	Embedder Embedder

	Sidecar *Sidecar

	Line string

	log *os.File
}

func (s Setup) Stop() {
	if s.Sidecar != nil {
		s.Sidecar.Stop()
	}
	if s.log != nil {
		s.log.Close()
	}
}

func off(format string, args ...any) Setup {
	return Setup{Line: "semantic index: off — " + fmt.Sprintf(format, args...)}
}

func FromEnv(dataDir string) Setup { return FromEnvWith(dataDir, filepath.Join(dataDir, ModelsDir)) }

// FromEnvWith is FromEnv with the model file looked for in models.
func FromEnvWith(dataDir, models string) Setup {
	id := strings.TrimSpace(os.Getenv(EnvModel))
	if id == "" {
		id = DefaultModel
	}
	spec, known := Specs[strings.ToLower(id)]
	if !known {
		return off("%s=%q is not a model this build knows (%s)", EnvModel, id,
			strings.Join(knownModels(), ", "))
	}
	timeout, err := duration(EnvTimeout)
	if err != nil {
		return off("%v", err)
	}
	if url := strings.TrimSpace(os.Getenv(EnvURL)); url != "" {
		client := &Client{
			Spec: spec, Base: func() string { return url }, Timeout: timeout,
			Key: strings.TrimSpace(os.Getenv(EnvKey)), Name: strings.TrimSpace(os.Getenv(EnvName)),
			Tokenize: strings.TrimSpace(os.Getenv(EnvTokenize)) == "1",
		}
		return Setup{Embedder: client, Line: "semantic index: " + spec.ID + " at a remote endpoint"}
	}
	file := strings.TrimSpace(os.Getenv(EnvFile))
	if file == "" {
		file = filepath.Join(models, spec.File)
	}
	if _, err := os.Stat(file); err != nil {
		return off("no model file at %s", file)
	}
	binary := strings.TrimSpace(os.Getenv(EnvServer))
	if binary == "" {
		found, err := exec.LookPath("llama-server")
		if err != nil {
			return off("no llama-server on PATH and no %s", EnvServer)
		}
		binary = found
	}
	if _, err := os.Stat(binary); err != nil {
		return off("no llama-server at %s", binary)
	}
	counts := map[string]int{}
	for _, name := range []string{EnvThreads, EnvParallel, EnvPort} {
		n, err := number(name)
		if err != nil {
			return off("%v", err)
		}
		counts[name] = n
	}
	log, err := openLog(filepath.Join(dataDir, LogFile))
	if err != nil {
		return off("the sidecar log cannot be opened: %v", err)
	}
	sidecar := &Sidecar{Binary: binary, File: file, Spec: spec, Log: log,
		Threads: counts[EnvThreads], Parallel: counts[EnvParallel], Port: counts[EnvPort]}
	client := &Client{
		Spec: spec, Base: sidecar.URL, Tokenize: true, Timeout: timeout,
		Version: FileVersion(file), Ready: sidecar.Wait,
	}
	return Setup{Embedder: client, Sidecar: sidecar, log: log,
		Line: "semantic index: " + spec.ID + " from " + file + ", log " + log.Name()}
}

func openLog(path string) (*os.File, error) {
	if info, err := os.Stat(path); err == nil && info.Size() > LogKeep {
		if err := os.Rename(path, path+".1"); err != nil {
			return nil, err
		}
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}

func duration(name string) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s=%q is not a duration", name, raw)
	}
	return d, nil
}

func number(name string) (int, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s=%q is not a count", name, raw)
	}
	return n, nil
}

func knownModels() []string {
	out := make([]string, 0, len(Specs))
	for id := range Specs {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

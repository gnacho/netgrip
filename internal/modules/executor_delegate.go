package modules

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/gnacho/netgrip/internal/executor"
)

const executorTokenPath = "/etc/netgrip/executor-token"

var (
	executorTokenOnce sync.Once
	executorToken     string
)

func getExecutorToken() string {
	executorTokenOnce.Do(func() {
		data, err := os.ReadFile(executorTokenPath)
		if err == nil {
			executorToken = strings.TrimSpace(string(data))
			return
		}
		buf := make([]byte, 16)
		if _, err := rand.Read(buf); err != nil {
			return
		}
		executorToken = hex.EncodeToString(buf)
		os.MkdirAll("/etc/netgrip", 0755)
		os.WriteFile(executorTokenPath, []byte(executorToken), 0600)
	})
	return executorToken
}

func ValidateExecutorToken(token string) bool {
	expected := getExecutorToken()
	if expected == "" {
		return false
	}
	// Constant time: this endpoint is reachable without a session.
	return subtle.ConstantTimeCompare([]byte(token), []byte(expected)) == 1
}

func GetExecutorToken() string {
	return getExecutorToken()
}

type ExecutorRequest struct {
	Ops []executor.Op `json:"ops"`
}

type ExecutorResponse struct {
	Ok    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// translateExecutorOp maps a remote op onto the internal allowlisted op it
// runs as. ok is false for kinds that are not plain executor ops
// (mqtt.configure validates and applies itself).
func translateExecutorOp(op executor.Op) (internal executor.Op, ok bool, err error) {
	switch op.Kind {
	case "uci_set", "uci_add_list", "uci_del_list", "uci_delete", "uci_commit":
		return op, true, nil
	case "service":
		if len(op.Args) < 2 {
			return executor.Op{}, false, fmt.Errorf("service requires 2 args")
		}
		action := op.Args[1]
		if action == "enable" || action == "disable" || action == "start" || action == "stop" || action == "restart" || action == "reload" {
			return executor.Op{Kind: "initd", Args: []string{op.Args[0], action}}, true, nil
		}
		return executor.Op{}, false, fmt.Errorf("unsupported service action: %s", action)
	case "install", "apk_install":
		return executor.Op{Kind: "pkg_add", Args: op.Args}, true, nil
	case "mqtt.configure":
		return executor.Op{}, false, nil
	default:
		return executor.Op{}, false, fmt.Errorf("op kind %q not supported by NetGrip executor", op.Kind)
	}
}

func runExecutorOp(op executor.Op) error {
	internal, ok, err := translateExecutorOp(op)
	if err != nil {
		return err
	}
	if !ok {
		return applyMQTTConfigureOp(op)
	}
	return executor.Run(internal)
}

// ExecuteOps runs a remote batch.
//
// Every op is validated before the first one runs, so a malformed op at the
// end of a plan no longer leaves the earlier sets staged. If an op fails
// halfway, the uncommitted deltas of the configs the batch wrote are
// dropped: they would otherwise ride along with the next commit of that
// config, from this panel or from anyone else. What was already committed
// stays (there is no snapshot on this path yet).
func ExecuteOps(req ExecutorRequest) ExecutorResponse {
	internals := make([]executor.Op, 0, len(req.Ops))
	for i, op := range req.Ops {
		internal, ok, err := translateExecutorOp(op)
		if err == nil && ok {
			err = executor.Validate(internal)
			if err == nil {
				// Refused before anything runs, like the shape checks: a
				// batch that would close the door must not get as far as
				// applying the half of it that comes first.
				err = checkRemoteOpPolicy(internal)
			}
			internals = append(internals, internal)
		}
		if err != nil {
			return ExecutorResponse{
				Ok:    false,
				Error: fmt.Sprintf("op %d (%s) rejected, nothing applied: %s", i, op.Kind, err),
			}
		}
	}

	// Taken before the batch runs and recorded after it succeeds, so the
	// operator can undo a remote change from the panel. Until now this path
	// wrote to flash leaving nothing behind: no journal entry, so the History
	// page did not even show that a change had happened.
	touched := stagedUCIConfigs(internals)
	snapshots := snapshotRemoteBatch(touched)

	for i, op := range req.Ops {
		if err := runExecutorOp(op); err != nil {
			msg := fmt.Sprintf("op %d (%s): %s", i, op.Kind, err)
			if rerr := executor.RevertStaged(stagedUCIConfigs(internals)...); rerr != nil {
				msg += "; dropping staged changes failed: " + rerr.Error()
			}
			// Deliberately not rolling back what was already committed:
			// NetPulse owns that decision and has its own plan rollback,
			// which builds inverse ops. Two reverts racing over the same
			// configs is worse than one, so this records what the batch
			// overwrote and says the change is partial.
			if len(snapshots) > 0 {
				if entry := RecordChange(snapshots, reloadsForRemoteBatch(touched)); entry.ID != "" {
					msg += fmt.Sprintf("; partially applied, undo entry %s", entry.ID)
				}
			}
			return ExecutorResponse{Ok: false, Error: msg}
		}
	}
	if len(snapshots) > 0 {
		RecordChange(snapshots, reloadsForRemoteBatch(touched))
	}
	return ExecutorResponse{Ok: true}
}

// stagedUCIConfigs lists, once each, the configs the uci ops write to.
func stagedUCIConfigs(ops []executor.Op) []string {
	seen := map[string]bool{}
	var out []string
	for _, op := range ops {
		switch op.Kind {
		case "uci_set", "uci_add_list", "uci_del_list", "uci_delete":
		default:
			continue
		}
		if len(op.Args) == 0 {
			continue
		}
		config, _, _ := strings.Cut(op.Args[0], ".")
		if config != "" && !seen[config] {
			seen[config] = true
			out = append(out, config)
		}
	}
	return out
}

package agents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"fewpeers/internal/agent"
)

func (m *Manager) runAPI(ctx context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
	if q.NativeID != "" || q.NativeVersion != "" {
		return agent.Result{}, errResume
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	relay, err := openRelay(ctx, q.Target, q.APIKey, m.apiTransport)
	if err != nil {
		return agent.Result{}, err
	}
	defer relay.close()
	q.APIKey = ""
	temp, err := os.MkdirTemp("", "fewpeers-api-")
	if err != nil {
		return agent.Result{}, errPrivateProcess
	}
	defer os.RemoveAll(temp)
	folder, err := filepath.EvalSymlinks(temp)
	if err != nil {
		return agent.Result{}, errPrivateProcess
	}
	peer, err := m.apiPeer(ctx, relay, folder)
	if err != nil {
		return agent.Result{}, err
	}
	defer peer.close()
	var result agent.Result
	switch q.Target.Executor {
	case "codex":
		result, err = peer.runCodex(q, emit)
	case "antigravity":
		q.Folder = folder
		result, err = peer.runACP(q, emit)
	default:
		return result, errAPI
	}
	result.NativeID, result.NativeVersion = "", ""
	requests := int(relay.requests.Load())
	recordRelayUsage(&result.Metrics, requests, relay.modelMS.Load())
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err == errAuth || err == errProtocol || err == nil && requests == 0 {
		return result, errAPI
	}
	return result, err
}

func recordRelayUsage(metrics *agent.Metrics, requests int, modelMS int64) {
	// Standard ACP can provide complete prompt totals without a call
	// count. Only compare counts when both sides actually measured one.
	counted := metrics.RequestsKnown || metrics.Requests > 0
	if counted && requests != metrics.Requests || requests > 0 && (!metrics.InputKnown || !metrics.OutputKnown) {
		metrics.Partial = true
	}
	metrics.Requests = requests
	metrics.RequestsKnown = true
	metrics.ModelMSKnown = requests > 0
	metrics.ModelMS = modelMS
}

func (m *Manager) apiPeer(ctx context.Context, relay *apiRelay, folder string) (*peerProcess, error) {
	// Never point these processes at an existing profile, login or shared
	// daemon. The API key is held only by the single-run relay.
	if runtime.GOOS != "darwin" {
		return nil, errPrivateProcess
	}
	env := []string{"HOME=" + folder, "TMPDIR=" + folder, "PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin", "LANG=en_US.UTF-8", "TERM=dumb", "NO_COLOR=1"}
	var args []string
	switch relay.target.Executor {
	case "codex":
		profile := filepath.Join(folder, ".codex")
		if err := os.Mkdir(profile, 0700); err != nil {
			return nil, errPrivateProcess
		}
		provider := "fewpeers-" + relay.target.Route
		env = append(env, "CODEX_HOME="+profile, "FEWPEERS_LOCAL_TOKEN="+relay.token)
		args = []string{"app-server", "-c", "cli_auth_credentials_store=\"file\"", "-c", "check_for_update_on_startup=false",
			"-c", fmt.Sprintf("model_provider=%q", provider),
			"-c", fmt.Sprintf(`model_providers.%s={name="FewPeers",base_url=%q,wire_api="responses",env_key="FEWPEERS_LOCAL_TOKEN",request_max_retries=0,stream_max_retries=0}`, provider, relay.base)}
	case "antigravity":
		env = append(env, "GEMINI_API_KEY="+relay.token, "GOOGLE_GEMINI_BASE_URL="+relay.base)
		args = []string{"acp", "--sandbox", "--disable-telemetry", "--include-default-customizations=false", "--gemini-dir", ".gemini", "--app-data-dir", "app"}
	default:
		return nil, errAPI
	}
	cmd := m.command(ctx, relay.target.Executor, folder, args...)
	cmd.Env = env
	binary, err := filepath.EvalSymlinks(cmd.Path)
	if err != nil {
		return nil, errMissing
	}
	const profile = `(version 1)
		(allow default)
		(deny network-outbound)
		(allow network-outbound (remote ip "localhost:*"))
		(deny file-write*)
		(allow file-write* (subpath (param "ROOT")) (literal "/dev/null"))
		(deny file-read-data (subpath (param "HOME")) (subpath "/Users") (subpath "/Volumes"))
		(allow file-read-data (subpath (param "ROOT")) (literal (param "PROGRAM")))`
	cmd.Path = "/usr/bin/sandbox-exec"
	cmd.Args = append([]string{cmd.Path, "-D", "ROOT=" + folder, "-D", "HOME=" + m.home, "-D", "PROGRAM=" + binary, "-p", profile}, append([]string{binary}, args...)...)
	peer, err := startProcess(ctx, cmd)
	if err != nil {
		return nil, err
	}
	peer.relay = relay
	if relay.target.Executor == "codex" {
		err = peer.initCodex()
	} else if err = peer.initACPFor("antigravity"); err == nil {
		_, err = peer.call("authenticate", object{"methodId": "gemini-api-key"}, nil)
	}
	if err != nil {
		peer.close()
		return nil, errPrivateProcess
	}
	return peer, nil
}

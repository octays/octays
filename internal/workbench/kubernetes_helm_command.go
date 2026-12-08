package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
	"octays/internal/vault"
)

var errHelmMissing = errors.New("helm executable unavailable")

// A Helm invocation receives only the selected context. Inline bearer tokens
// stay out of process arguments and the temporary configuration file.
func (p savedKubeProfile) helmConfig(store *vault.Vault) (*api.Config, string, error) {
	if p.Bearer == nil {
		cfg, err := p.loadConfig(store)
		if err != nil {
			return nil, "", err
		}
		raw, err := cfg.ContextConfig(p.Context)
		return raw, "", err
	}
	if !p.Bearer.ValidServer() {
		return nil, "", errors.New("invalid Kubernetes API server")
	}
	token, err := p.bearerToken(store)
	if err != nil {
		return nil, "", err
	}
	raw := api.NewConfig()
	raw.CurrentContext = "workspace"
	raw.Contexts["workspace"] = &api.Context{Cluster: "cluster", AuthInfo: "user"}
	raw.Clusters["cluster"] = &api.Cluster{Server: p.Bearer.Server, CertificateAuthority: p.Bearer.CAFile}
	raw.AuthInfos["user"] = &api.AuthInfo{TokenFile: p.Bearer.TokenFile}
	return raw, token, nil
}

func runKubeHelm(ctx context.Context, p *savedKubeProfile, store *vault.Vault, args ...string) ([]byte, error) {
	bin, err := exec.LookPath("helm")
	if err != nil {
		return nil, errHelmMissing
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Minute)
	defer cancel()
	env := []string{}
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		if key != "KUBECONFIG" && !strings.HasPrefix(key, "HELM_KUBE") && key != "HELM_NAMESPACE" && key != "HELM_DEBUG" {
			env = append(env, v)
		}
	}
	if p != nil {
		raw, token, err := p.helmConfig(store)
		if err != nil {
			return nil, err
		}
		f, err := os.CreateTemp("", "octays-helm-*.yaml")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name())
		data, err := clientcmd.Write(*raw)
		if err == nil {
			_, err = f.Write(data)
		}
		closeErr := f.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		env = append(env, "KUBECONFIG="+f.Name())
		if token != "" {
			env = append(env, "HELM_KUBETOKEN="+token)
		}
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return nil, fmt.Errorf("Helm: %s", message)
		}
	}
	return output, err
}

type helmEntry struct{ Name, Namespace, Status, Chart, Version, Description, URL string }

func helmReleases(ctx context.Context, p savedKubeProfile, store *vault.Vault, ns string) ([]helmEntry, error) {
	var rows []helmEntry
	for {
		args := []string{"list", "--output", "json", "--max", "128", "--offset", strconv.Itoa(len(rows))}
		if ns == "" {
			args = append(args, "--all-namespaces")
		} else {
			args = append(args, "--namespace", ns)
		}
		data, err := runKubeHelm(ctx, &p, store, args...)
		if err != nil {
			return nil, err
		}
		var batch []helmEntry
		if err = json.Unmarshal(data, &batch); err != nil {
			return nil, err
		}
		rows = append(rows, batch...)
		if len(batch) < 128 {
			return rows, nil
		}
	}
}

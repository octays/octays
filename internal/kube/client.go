// Package kube reads namespaced Kubernetes resources for the desktop workspace.
package kube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	events "k8s.io/api/events/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
)

// Config retains the loaded configuration in memory, including paths resolved
// relative to the source file. Selecting a context never edits the source.
type Config struct {
	raw      *api.Config
	Contexts []string
	Current  string
}

// SourceFiles captures the current default loading order so a saved cluster
// still uses the same kubeconfig files if KUBECONFIG changes on a later run.
func SourceFiles(path string) ([]string, error) {
	paths := []string{path}
	if path == "" {
		paths = clientcmd.NewDefaultClientConfigLoadingRules().GetLoadingPrecedence()
	}
	var files []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(files, abs) {
			files = append(files, abs)
		}
	}
	return files, nil
}

func Load(files []string) (*Config, error) {
	rules := clientcmd.ClientConfigLoadingRules{Precedence: files}
	if len(files) == 1 {
		rules.ExplicitPath = files[0]
	}
	return loadedConfig(rules.Load())
}

func Parse(data []byte) (*Config, error) {
	return loadedConfig(clientcmd.Load(data))
}

func loadedConfig(raw *api.Config, err error) (*Config, error) {
	if err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(raw.Contexts))
	if len(names) == 0 {
		return nil, errors.New("kubeconfig contains no contexts")
	}
	current := raw.CurrentContext
	if !slices.Contains(names, current) {
		current = names[0]
	}
	return &Config{raw: raw, Contexts: names, Current: current}, nil
}

// ContextConfig returns the selected context with source-relative paths resolved.
func (c *Config) ContextConfig(name string) (*api.Config, error) {
	raw := c.raw.DeepCopy()
	raw.CurrentContext = name
	if err := api.MinifyConfig(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// Snapshot embeds source-relative credentials for one context. File imports
// have already resolved paths using the source file's directory.
func (c *Config) Snapshot(name string) ([]byte, string, error) {
	raw, err := c.ContextConfig(name)
	if err != nil {
		return nil, "", err
	}
	ctx := raw.Contexts[name]
	cluster := raw.Clusters[ctx.Cluster]
	if cluster == nil || cluster.Server == "" {
		return nil, "", errors.New("missing Kubernetes API server")
	}
	paths := []string{cluster.CertificateAuthority}
	user := raw.AuthInfos[ctx.AuthInfo]
	if user != nil {
		paths = append(paths, user.ClientCertificate, user.ClientKey, user.TokenFile)
	}
	for _, path := range paths {
		if path != "" && !filepath.IsAbs(path) {
			return nil, "", errors.New("use embedded credentials or absolute paths in pasted kubeconfig")
		}
	}
	if err := api.FlattenConfig(raw); err != nil {
		return nil, "", err
	}
	if user != nil && user.TokenFile != "" {
		token, err := os.ReadFile(user.TokenFile)
		if err != nil {
			return nil, "", err
		}
		user.Token = strings.TrimSpace(string(token))
		user.TokenFile = ""
	}
	data, err := clientcmd.Write(*raw)
	return data, cluster.Server + "\x00" + ctx.AuthInfo, err
}

func (c *Config) StartAllNamespaces(name string) bool {
	ctx := c.raw.Contexts[name]
	if ctx == nil || ctx.Namespace != "" {
		return false
	}
	cluster := c.raw.Clusters[ctx.Cluster]
	return cluster != nil && rancherDownstream(cluster.Server)
}

func (c *Config) Namespace(name string) string {
	if ctx := c.raw.Contexts[name]; ctx != nil && ctx.Namespace != "" {
		return ctx.Namespace
	}
	return "default"
}

var codecs = func() serializer.CodecFactory {
	scheme := runtime.NewScheme()
	if err := core.AddToScheme(scheme); err != nil {
		panic(err)
	}
	if err := apps.AddToScheme(scheme); err != nil {
		panic(err)
	}
	if err := events.AddToScheme(scheme); err != nil {
		panic(err)
	}
	return serializer.NewCodecFactory(scheme)
}()

type Client struct {
	dynamic           dynamic.Interface
	api, apps, events *rest.RESTClient
	streamConfig      *rest.Config
}

func (c *Config) Connect(name string) (*Client, error) {
	if c.raw.Contexts[name] == nil {
		return nil, errors.New("unknown Kubernetes context")
	}
	cfg, err := clientcmd.NewNonInteractiveClientConfig(*c.raw.DeepCopy(), name, &clientcmd.ConfigOverrides{}, nil).ClientConfig()
	if err != nil {
		return nil, err
	}
	return newClient(cfg)
}

func newClient(cfg *rest.Config) (*Client, error) {
	cfg.Timeout = 20 * time.Second
	if cfg.ExecProvider != nil {
		cfg.ExecProvider.StdinUnavailable = true
		cfg.ExecProvider.StdinUnavailableMessage = "Octays has no interactive authentication prompt"
	}
	cfg.APIPath = "/api"
	cfg.GroupVersion = &core.SchemeGroupVersion
	cfg.NegotiatedSerializer = codecs.WithoutConversion()
	httpClient, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, err
	}
	client, err := rest.RESTClientForConfigAndClient(cfg, httpClient)
	if err != nil {
		return nil, err
	}
	streamConfig := rest.CopyConfig(cfg)
	streamConfig.Timeout = 0
	cfg.APIPath = "/apis"
	cfg.GroupVersion = &apps.SchemeGroupVersion
	appClient, err := rest.RESTClientForConfigAndClient(cfg, httpClient)
	if err != nil {
		return nil, err
	}
	cfg.GroupVersion = &events.SchemeGroupVersion
	eventClient, err := rest.RESTClientForConfigAndClient(cfg, httpClient)
	if err != nil {
		return nil, err
	}
	dyn, err := dynamic.NewForConfigAndClient(cfg, httpClient)
	if err != nil {
		return nil, err
	}
	return &Client{dynamic: dyn, api: client, apps: appClient, events: eventClient, streamConfig: streamConfig}, nil
}

type Pod struct {
	restartVersion         string
	Name, Status           string
	Ready, Total, Restarts int
	Containers             []string
}

// Row contains only the fields displayed by the namespace browser.
type Row struct {
	ReferenceVersion        string
	KindGroup               string
	Instances, Custom       *Resource
	Related                 *Row
	UID, ControllerUID      string
	Kind, Resource          string
	Pod                     *Pod
	Namespace, Name, Detail string
	Containers              []string
}

type Page struct {
	Workload *WorkloadCursor
	Partial  bool
	Rows     []Row
	Next     string
	Scoped   *NamespaceCursor
}

// Read addresses exactly one resource and verb. Named GET remains available
// even when a role cannot list the resource collection.
func (c *Client) Read(ctx context.Context, ns, resource, name, cursor string) (Page, error) {
	if !ClusterScoped(resource) && (ns != "" || name != "") && len(validation.IsDNS1123Label(ns)) != 0 {
		return Page{}, errors.New("invalid Kubernetes namespace")
	}
	client := c.api
	switch resource {
	case "namespaces":
		if name == "" {
			return c.namespacePage(ctx, cursor)
		}
		return c.readDynamic(ctx, "", kinds[resource], name, cursor)
	case "deployments":
		client = c.apps
	case "events":
		// RBAC grants the core and events.k8s.io endpoints separately. Keep a
		// continuation on the API group that issued it.
		if token, ok := strings.CutPrefix(cursor, "events/v1:"); ok {
			return readEventsPage(ctx, c.events, ns, name, token)
		}
		token := strings.TrimPrefix(cursor, "core/v1:")
		page, err := readResource(ctx, c.api, ns, resource, name, token)
		if cursor == "" && (apierrors.IsForbidden(err) || apierrors.IsNotFound(err)) {
			return readEventsPage(ctx, c.events, ns, name, "")
		}
		if page.Next != "" {
			page.Next = "core/v1:" + page.Next
		}
		return page, err
	case "pods", "services":
	default:
		r, ok := kinds[resource]
		if !ok {
			return Page{}, errors.New("unsupported Kubernetes resource")
		}
		return c.readDynamic(ctx, ns, r, name, cursor)
	}
	return readResource(ctx, client, ns, resource, name, cursor)
}

func readEventsPage(ctx context.Context, client *rest.RESTClient, ns, name, cursor string) (Page, error) {
	page, err := readResource(ctx, client, ns, "events", name, cursor)
	for i := range page.Rows {
		page.Rows[i].Custom = &Resource{Name: "events", Kind: "Event", Group: "events.k8s.io", Version: "v1"}
	}
	if page.Next != "" {
		page.Next = "events/v1:" + page.Next
	}
	return page, err
}

func readResource(ctx context.Context, client *rest.RESTClient, ns, resource, name, cursor string) (Page, error) {
	return readFiltered(ctx, client, ns, resource, name, cursor, "")
}
func readFiltered(ctx context.Context, client *rest.RESTClient, ns, resource, name, cursor, selector string) (Page, error) {
	req := client.Get().NamespaceIfScoped(ns, ns != "").Resource(resource)
	if name != "" {
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return Page{}, errors.New("invalid resource name")
		}
		obj, err := req.Name(name).Do(ctx).Get()
		if err != nil {
			return Page{}, err
		}
		row, err := resourceRow(obj)
		row.Kind, row.Resource = kinds[resource].Kind, resource
		return Page{Rows: []Row{row}}, err
	}
	if selector != "" {
		req.Param("fieldSelector", selector)
	}
	req.Param("limit", "100")
	if cursor != "" {
		req.Param("continue", cursor)
	}
	obj, err := req.Do(ctx).Get()
	if err != nil {
		return Page{}, err
	}
	list, err := meta.ListAccessor(obj)
	if err != nil {
		return Page{}, err
	}
	page := Page{Next: list.GetContinue()}
	err = meta.EachListItem(obj, func(item runtime.Object) error {
		row, err := resourceRow(item)
		row.Kind, row.Resource = kinds[resource].Kind, resource
		if row.Namespace == "" {
			row.Namespace = ns
		}
		if err == nil {
			page.Rows = append(page.Rows, row)
		}
		return err
	})
	return page, err
}

func resourceRow(obj runtime.Object) (Row, error) {
	switch r := obj.(type) {
	case *core.Pod:
		p := summarize(r)
		row := Row{Namespace: r.Namespace, Pod: &p, Name: p.Name, Detail: fmt.Sprintf("%s  ·  %d/%d  ·  ↻ %d", p.Status, p.Ready, p.Total, p.Restarts), Containers: p.Containers}
		row.setOwnership(r)
		return row, nil
	case *apps.Deployment:
		desired := int32(1)
		if r.Spec.Replicas != nil {
			desired = *r.Spec.Replicas
		}
		row := Row{Namespace: r.Namespace, Name: r.Name, Detail: fmt.Sprintf("%d/%d", r.Status.ReadyReplicas, desired)}
		row.setOwnership(r)
		return row, nil
	case *core.Service:
		return Row{UID: string(r.UID), Namespace: r.Namespace, Name: r.Name, Detail: string(r.Spec.Type) + "  ·  " + r.Spec.ClusterIP}, nil
	case *events.Event:
		return eventRow(r.Namespace, r.Name, string(r.UID), r.Regarding.Kind+"/"+r.Regarding.Name+"  ·  "+r.Reason+"  "+r.Note, r.Regarding), nil
	case *core.Event:
		return eventRow(r.Namespace, r.Name, string(r.UID), r.InvolvedObject.Kind+"/"+r.InvolvedObject.Name+"  ·  "+r.Reason+"  "+r.Message, r.InvolvedObject), nil
	default:
		return Row{}, fmt.Errorf("unexpected Kubernetes response %T", obj)
	}
}

func summarize(p *core.Pod) Pod {
	row := Pod{restartVersion: podRestartVersion(p), Name: p.Name, Status: string(p.Status.Phase), Total: len(p.Spec.Containers)}
	for _, c := range p.Spec.Containers {
		row.Containers = append(row.Containers, c.Name)
	}
	for _, c := range p.Spec.InitContainers {
		row.Containers = append(row.Containers, c.Name)
	}
	for _, c := range p.Spec.EphemeralContainers {
		row.Containers = append(row.Containers, c.Name)
	}
	for _, s := range p.Status.ContainerStatuses {
		if s.Ready {
			row.Ready++
		}
		row.Restarts += int(s.RestartCount)
		if s.State.Waiting != nil && s.State.Waiting.Reason != "" {
			row.Status = s.State.Waiting.Reason
		} else if s.State.Terminated != nil && s.State.Terminated.ExitCode != 0 {
			row.Status = s.State.Terminated.Reason
		}
	}
	for _, s := range p.Status.InitContainerStatuses {
		row.Restarts += int(s.RestartCount)
		if s.State.Waiting != nil && s.State.Waiting.Reason != "" {
			row.Status = "Init:" + s.State.Waiting.Reason
			break
		}
	}
	if p.DeletionTimestamp != nil {
		row.Status = "Terminating"
	}
	return row
}

const maxLogBytes = 64 << 10

func podLogRequest(client *rest.RESTClient, namespace, pod, container string) (*rest.Request, error) {
	if len(validation.IsDNS1123Label(namespace)) != 0 || len(validation.IsDNS1123Subdomain(pod)) != 0 {
		return nil, errors.New("invalid Kubernetes log target")
	}
	req := client.Get().Namespace(namespace).Resource("pods").Name(pod).SubResource("log").Param("tailLines", "200")
	if container != "" {
		req.Param("container", container)
	}
	return req, nil
}

func (c *Client) FollowLogs(ctx context.Context, namespace, pod, container string, out io.Writer) error {
	client, err := rest.RESTClientFor(c.streamConfig)
	if err != nil {
		return err
	}
	req, err := podLogRequest(client, namespace, pod, container)
	if err != nil {
		return err
	}
	body, err := req.Param("follow", "true").Stream(ctx)
	if err != nil {
		return err
	}
	defer body.Close()
	_, err = io.Copy(out, body)
	return err
}

func (c *Client) PreviousLogs(ctx context.Context, namespace, pod, container string) (string, error) {
	req, err := podLogRequest(c.api, namespace, pod, container)
	if err != nil {
		return "", err
	}
	req.Param("limitBytes", strconv.Itoa(maxLogBytes))
	req.Param("previous", "true")
	body, err := req.Stream(ctx)
	if err != nil {
		return "", err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, maxLogBytes))
	return string(data), err
}

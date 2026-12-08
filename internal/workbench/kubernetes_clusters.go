package workbench

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"octays/internal/kube"
	"octays/internal/vault"
)

// Files preserves kubeconfig merge precedence. Context alone is not an
// identity: two independently imported files often both call it "default".
type savedKubeProfile struct {
	CredentialRevision string             `json:"credential_revision,omitempty"`
	ProfileID          string             `json:"profile_id,omitempty"`
	StartAll           bool               `json:"start_all_namespaces,omitempty"`
	Snapshot           []byte             `json:"config_blob,omitempty"`
	InlineID           string             `json:"inline_id,omitempty"`
	Bearer             *kube.BearerConfig `json:"bearer,omitempty"`
	Files              []string           `json:"files,omitempty"`
	Context            string             `json:"context"`
	Alias              string             `json:"alias,omitempty"`
	DefaultNamespace   string             `json:"default_namespace,omitempty"`
}

func (p savedKubeProfile) key() string {
	if p.ProfileID != "" {
		return p.ProfileID
	}
	return p.sourceKey()
}
func (p savedKubeProfile) sourceKey() string {
	data, _ := json.Marshal(struct {
		Files    []string
		Context  string
		Bearer   *kube.BearerConfig `json:",omitempty"`
		InlineID string             `json:",omitempty"`
	}{p.Files, p.Context, p.Bearer, p.InlineID})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func (p savedKubeProfile) title() string {
	if p.Alias != "" {
		return p.Alias
	}
	return p.Context
}
func (p savedKubeProfile) shortSource() string {
	if p.Bearer != nil {
		return p.Bearer.Server
	}
	if len(p.Files) == 0 {
		return "Kubeconfig"
	}
	path := p.Files[0]
	return filepath.Join(filepath.Base(filepath.Dir(path)), filepath.Base(path))
}
func (p savedKubeProfile) sourceLabel() string {
	if p.Bearer != nil {
		return "Bearer Token · " + p.Bearer.Server
	}
	if p.InlineID != "" {
		return "Kubeconfig · " + p.Context
	}
	return strings.Join(p.Files, " · ")
}

const kubeBearerSecretPrefix = "kubernetes:bearer:"

func (p savedKubeProfile) secretName() string {
	name := kubeBearerSecretPrefix + p.key()
	if p.CredentialRevision != "" {
		name += ":" + p.CredentialRevision
	}
	return name
}
func (p savedKubeProfile) usesVault() bool { return p.Bearer != nil && p.Bearer.TokenFile == "" }

func (p savedKubeProfile) validSource() bool {
	if p.Bearer != nil {
		return len(p.Files) == 0 && p.Bearer.ValidServer()
	}
	return len(p.Files) > 0 || (p.InlineID != "" && len(p.Snapshot) > 0)
}

func (p savedKubeProfile) connect(store *vault.Vault) (*kube.Client, error) {
	if p.Bearer != nil {
		token, err := p.bearerToken(store)
		if err != nil {
			return nil, err
		}
		return p.Bearer.Connect(token)
	}
	cfg, err := p.loadConfig(store)
	if err != nil {
		return nil, err
	}
	return cfg.Connect(p.Context)
}

func (p savedKubeProfile) loadConfig(store *vault.Vault) (*kube.Config, error) {
	if len(p.Snapshot) == 0 {
		return kube.Load(p.Files)
	} // Profiles saved before snapshots.
	if store == nil {
		return nil, vault.ErrKeystoreUnavailable
	}
	value, err := store.OpenDatabaseValue("kubeconfig:"+p.key(), p.Snapshot)
	if err != nil {
		return nil, err
	}
	return kube.Parse([]byte(value))
}

func (p savedKubeProfile) bearerToken(store *vault.Vault) (string, error) {
	if !p.usesVault() {
		return "", nil
	}
	if store == nil {
		return "", vault.ErrKeystoreUnavailable
	}
	value, found, err := store.Get(p.secretName())
	if err == nil && !found {
		return "", errors.New("bearer token missing from credential vault")
	}
	return value, err
}

type savedKubeView struct {
	KnownNamespaces []string `json:"known_namespaces,omitempty"`
	AllNamespaces   bool     `json:"all_namespaces,omitempty"`
	Namespace       string   `json:"namespace"`
	Resource        string   `json:"resource"`
}
type savedKubeViews struct {
	Active   string                   `json:"active,omitempty"`
	Clusters map[string]savedKubeView `json:"clusters,omitempty"`
}

type kubeCatalog struct {
	editor    *kubeEditor
	menu      kubeMenu
	clusters  []*kubeWorkspace
	active    *kubeWorkspace
	importJob kubeJob
	addForm   *kubeAddForm
}

// Bind a new import to its existing entry even after that entry changed source.
func bindKubeProfile(p *savedKubeProfile, profiles map[string]savedKubeProfile) {
	source := p.sourceKey()
	for id, old := range profiles {
		if old.sourceKey() == source {
			p.ProfileID = id
			return
		}
	}
	if _, occupied := profiles[source]; occupied {
		p.ProfileID = rand.Text()
	}
}

func (c *kubeCatalog) stop() {
	if c.editor != nil {
		c.editor.job.stop()
		c.editor = nil
	}
	c.importJob.stop()
	for _, k := range c.clusters {
		k.stop()
	}
}
func (c *kubeCatalog) pump() {
	if c.editor != nil {
		c.editor.job.pump()
	}
	c.importJob.pump()
	for _, k := range c.clusters {
		k.pump()
	}
}

func (c *kubeCatalog) profiles() map[string]savedKubeProfile {
	if len(c.clusters) == 0 {
		return nil
	}
	profiles := make(map[string]savedKubeProfile, len(c.clusters))
	for _, k := range c.clusters {
		profiles[k.id] = k.profile
	}
	return profiles
}

func (c *kubeCatalog) views() *savedKubeViews {
	if c.active == nil {
		return nil
	}
	view := &savedKubeViews{Active: c.active.id, Clusters: make(map[string]savedKubeView, len(c.clusters))}
	for _, k := range c.clusters {
		view.Clusters[k.id] = savedKubeView{KnownNamespaces: slices.Clone(k.nsPicker.manual), AllNamespaces: k.allNamespaces, Namespace: k.namespace.value(), Resource: k.resource}
	}
	return view
}

func (c *kubeCatalog) find(id string) *kubeWorkspace {
	for _, k := range c.clusters {
		if k.id == id {
			return k
		}
	}
	return nil
}

// A settings reload from another window reconciles membership while retaining
// this window's current namespace, selection, responses and in-flight jobs.
func (c *kubeCatalog) restoreProfiles(profiles map[string]savedKubeProfile) {
	if len(profiles) == 0 && len(c.clusters) == 0 {
		return
	}
	var next []*kubeWorkspace
	for id, p := range profiles {
		if p.Context == "" || !p.validSource() || id != p.key() {
			continue
		}
		k := c.find(id)
		if k == nil {
			k = &kubeWorkspace{id: id, resource: "pods", allNamespaces: p.StartAll}
			k.namespace.SetText(p.DefaultNamespace)
		} else {
			before := k.profile
			before.Alias = p.Alias
			if !reflect.DeepEqual(before, p) {
				k.stop()
				k.clearList()
				k.helm = kubeHelmView{}
				k.nsPicker = kubeNamespacePicker{manual: k.nsPicker.manual}
				if before.DefaultNamespace != p.DefaultNamespace || before.StartAll != p.StartAll {
					k.namespace.SetText(p.DefaultNamespace)
					k.allNamespaces = p.StartAll
				}
			}
		}
		k.profile = p
		next = append(next, k)
	}
	slices.SortFunc(next, func(a, b *kubeWorkspace) int {
		if order := cmp.Compare(a.profile.Context, b.profile.Context); order != 0 {
			return order
		}
		if order := slices.Compare(a.profile.Files, b.profile.Files); order != 0 {
			return order
		}
		return cmp.Compare(a.id, b.id)
	})
	for _, old := range c.clusters {
		if !slices.Contains(next, old) {
			old.stop()
		}
	}
	c.clusters = next
	if !slices.Contains(next, c.active) {
		var active *kubeWorkspace
		if len(next) > 0 {
			active = next[0]
		}
		c.setActive(active)
	}
}
func (c *kubeCatalog) restoreViews(v *savedKubeViews) {
	if v == nil {
		return
	}
	for _, k := range c.clusters {
		if pref, ok := v.Clusters[k.id]; ok {
			if pref.Namespace != "" {
				k.namespace.SetText(pref.Namespace)
			}
			k.allNamespaces = pref.AllNamespaces
			k.nsPicker.manual = nil
			for _, ns := range pref.KnownNamespaces {
				if validKubeNamespace(ns) && !slices.Contains(k.nsPicker.manual, ns) {
					k.nsPicker.manual = append(k.nsPicker.manual, ns)
				}
			}
			if slices.Contains(kubeResources, pref.Resource) {
				k.resource = pref.Resource
			}
		}
	}
	if active := c.find(v.Active); active != nil {
		c.setActive(active)
	}
}

type kubeImport struct {
	profiles map[string]savedKubeProfile
	selected string
	err      error
}

func (state *State) importKubeConfigs(paths []string, pasted, alias string, nameContexts bool) {
	catalog := &state.kubernetes
	if catalog.importJob.done != nil {
		return
	}
	store := state.secrets.vault
	existing := catalog.profiles()
	f := catalog.addForm
	editID := ""
	var fromFiles []string
	if f != nil && f.edit != nil {
		editID = f.edit.id
		if pasted != "" {
			fromFiles = slices.Clone(f.original.Files)
		}
	}
	startKubeJob(&catalog.importJob, state.options.Invalidate, func(ctx context.Context) (kubeImport, error) {
		result := kubeImport{profiles: make(map[string]savedKubeProfile)}
		for _, path := range paths {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			var files []string
			var cfg *kube.Config
			var err error
			if pasted != "" {
				cfg, err = kube.Parse([]byte(pasted))
			} else {
				files, err = kube.SourceFiles(path)
				if err == nil {
					cfg, err = kube.Load(files)
				}
			}
			if err == nil && store == nil {
				err = vault.ErrKeystoreUnavailable
			}
			if err != nil {
				result.err = errors.Join(result.err, err)
				continue
			}
			for _, name := range cfg.Contexts {
				p := savedKubeProfile{Files: files, Context: name, DefaultNamespace: cfg.Namespace(name), StartAll: cfg.StartAllNamespaces(name)}
				data, origin, err := cfg.Snapshot(name)
				if len(fromFiles) > 0 {
					p.Files = fromFiles
				} else if pasted != "" {
					hash := sha256.Sum256([]byte(origin))
					p.InlineID = hex.EncodeToString(hash[:])
				}
				if editID != "" {
					p.ProfileID = editID
				} else {
					bindKubeProfile(&p, existing)
				}
				id := p.key()
				if err == nil {
					p.Snapshot, err = store.SealDatabaseValue("kubeconfig:"+id, string(data))
				}
				if err != nil {
					result.err = errors.Join(result.err, fmt.Errorf("%s: %w", name, err))
					continue
				}
				if editID != "" {
					id = p.sourceKey()
				}
				result.profiles[id] = p
				if result.selected == "" && name == cfg.Current {
					result.selected = id
				}
			}
		}
		return result, nil
	}, func(result kubeImport) {
		catalog.importJob.err = result.err
		if len(result.profiles) == 0 {
			if f := catalog.addForm; f != nil && result.err != nil {
				f.err = result.err.Error()
				catalog.importJob.err = nil
			}
			return
		}
		if result.selected == "" {
			ids := slices.Sorted(maps.Keys(result.profiles))
			result.selected = ids[0]
		}
		if editID != "" {
			if result.err != nil {
				f.err = result.err.Error()
				return
			}
			if len(result.profiles) == 1 {
				state.saveEditedKubeConfig(f, result.profiles[result.selected])
				return
			}
			f.review = &result
			f.contextID = result.selected
			for id, p := range result.profiles {
				if p.Context == f.original.Context {
					f.contextID = id
				}
			}
			return
		}
		aliases := map[string]string{}
		if alias != "" {
			aliases[result.selected] = alias
		}
		if f := catalog.addForm; f != nil && (nameContexts || (len(result.profiles) > 1 && alias != "")) {
			f.review = &result
			for _, id := range slices.Sorted(maps.Keys(result.profiles)) {
				p := result.profiles[id]
				row := &kubeContextName{id: id, profile: p}
				if existing := catalog.find(id); existing != nil {
					row.original = existing.profile.Alias
				}
				row.alias.SetText(row.original)
				if initial, ok := aliases[id]; ok {
					row.alias.SetText(initial)
				}
				f.names = append(f.names, row)
			}
			slices.SortStableFunc(f.names, func(a, b *kubeContextName) int {
				if order := cmp.Compare(a.profile.Context, b.profile.Context); order != 0 {
					return order
				}
				return cmp.Compare(a.profile.sourceLabel(), b.profile.sourceLabel())
			})
			if result.err != nil {
				f.err = result.err.Error()
			}
			return
		}
		state.saveKubeImport(result, aliases)
	})
}

func (state *State) saveKubeImport(result kubeImport, aliases map[string]string) {
	catalog := &state.kubernetes
	previous := catalog.profiles()
	previousActive := catalog.active
	profiles := catalog.profiles()
	if profiles == nil {
		profiles = map[string]savedKubeProfile{}
	}
	for id, p := range result.profiles {
		// The file may now point at a different server or identity.
		if existing := catalog.find(id); existing != nil {
			p.Alias = existing.profile.Alias
			existing.nsPicker.job.stop()
			existing.nsPicker = kubeNamespacePicker{}
			existing.clearList()
			existing.started = false
		}
		if alias, ok := aliases[id]; ok {
			p.Alias = alias
		}
		profiles[id] = p
	}
	catalog.restoreProfiles(profiles)
	selected := catalog.find(result.selected)
	if selected == nil {
		selected = catalog.clusters[0]
	}
	catalog.setActive(selected)
	if err := state.saveWithResult(); err != nil {
		catalog.restoreProfiles(previous)
		catalog.setActive(previousActive)
		catalog.importJob.err = err
		if f := catalog.addForm; f != nil {
			f.err = err.Error()
		}
		return
	}
	if state.modal == modalKubeAdd {
		state.closeModal()
	}
	state.activateKubeCluster(catalog.active)
}
func (c *kubeCatalog) setActive(k *kubeWorkspace) {
	if c.active != nil && c.active != k {
		c.active.stopLogFollow()
	}
	c.active = k
}

func (state *State) activateKubeCluster(k *kubeWorkspace) {
	state.kubernetes.menu = kubeMenu{}
	state.kubernetes.setActive(k)
	if k != nil && !k.started && (k.allNamespaces || k.namespace.value() != "") {
		state.readKubeResource(false, false)
	}
	state.save()
}
func (state *State) removeKubeCluster(k *kubeWorkspace) {
	c := &state.kubernetes
	if k.profile.usesVault() {
		if state.secrets.vault == nil {
			c.importJob.err = vault.ErrKeystoreUnavailable
			return
		}
		if err := state.secrets.vault.Delete(k.profile.secretName()); err != nil {
			c.importJob.err = err
			return
		}
	}
	profiles := c.profiles()
	delete(profiles, k.id)
	c.restoreProfiles(profiles)
	state.activateKubeCluster(c.active)
}

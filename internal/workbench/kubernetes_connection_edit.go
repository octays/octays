package workbench

import (
	"crypto/rand"
	"reflect"
	"slices"
	"strings"

	"octays/internal/vault"
)

func (s *State) openKubeConnectionEditor(k *kubeWorkspace) {
	if s.kubernetes.importJob.done != nil {
		return
	}
	s.openKubeAdd()
	f := s.kubernetes.addForm
	f.edit, f.original = k, k.profile
	p := k.profile
	f.alias.SetText(p.Alias)
	f.name.SetText(p.Context)
	f.namespace.SetText(p.DefaultNamespace)
	if b := p.Bearer; b != nil {
		f.method = 1
		f.server.SetText(b.Server)
		f.ca.SetText(b.CAFile)
		f.tokenFile = b.TokenFile
		f.advanced = b.CAFile != ""
		return
	}
	f.paths = slices.Clone(p.Files)
	f.source = 1
	// Decrypt only on an explicit edit. A broken old source can still be
	// replaced using either the file picker or the YAML field.
	cfg, err := p.loadConfig(s.secrets.vault)
	if err == nil {
		var data []byte
		data, _, err = cfg.Snapshot(p.Context)
		if err == nil {
			f.loadedConfig = strings.TrimSpace(string(data))
			f.config.SetText(f.loadedConfig)
		}
	}
	if err != nil {
		f.err = err.Error()
	}
}

func (f *kubeAddForm) canKeepToken(server string) bool {
	return f.edit != nil && f.original.usesVault() && f.original.Bearer.Server == strings.TrimRight(server, "/")
}

func (s *State) saveEditedKubeConfig(f *kubeAddForm, p savedKubeProfile) {
	p.Alias = f.alias.value()
	s.persistKubeConnection(f, p, "")
}

// Persist credential changes together with the profile. Do not notify other
// windows while the vault transaction holds its lock.
func (s *State) persistKubeConnection(f *kubeAddForm, p savedKubeProfile, token string) {
	c := &s.kubernetes
	old := c.find(p.key())
	if f.edit != nil {
		if old != f.edit || !reflect.DeepEqual(old.profile, f.original) {
			f.err = s.messages.Kubernetes.ConnectionChanged
			return
		}
		for _, k := range c.clusters {
			if k != old && k.profile.sourceKey() == p.sourceKey() {
				f.err = s.messages.Kubernetes.DuplicateConnection
				return
			}
		}
	}
	var changes []vault.Change
	// A request holding the old endpoint must never pick up a token entered
	// for its replacement. Retire the former reference in the same transaction.
	if p.usesVault() {
		if token != "" {
			p.CredentialRevision = rand.Text()
			changes = append(changes, vault.Change{Name: p.secretName(), Value: token})
		} else if old != nil {
			p.CredentialRevision = old.profile.CredentialRevision
		}
	}
	if old != nil && old.profile.usesVault() && (!p.usesVault() || old.profile.secretName() != p.secretName()) {
		changes = append(changes, vault.Change{Name: old.profile.secretName(), Delete: true})
	}
	previous, active := c.profiles(), c.active
	profiles := c.profiles()
	if profiles == nil {
		profiles = map[string]savedKubeProfile{}
	}
	profiles[p.key()] = p
	before := s.lastSaved
	commit := func() error {
		c.restoreProfiles(profiles)
		c.active = c.find(p.key())
		return s.saveWithResultWithoutRefresh()
	}
	var err error
	switch {
	case len(changes) == 0:
		err = commit()
	case s.secrets.vault == nil:
		err = vault.ErrKeystoreUnavailable
	default:
		err = s.secrets.vault.ApplyWithCommit(changes, commit)
	}
	if err != nil {
		c.restoreProfiles(previous)
		c.active = active
		f.err = err.Error()
		return
	}
	s.configurationSaved(changedSavedFields(before, s.lastSaved), false, false)
	s.closeModal()
	c.importJob.stop()
	s.activateKubeCluster(c.active)
}

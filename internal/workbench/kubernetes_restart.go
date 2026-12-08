package workbench

import (
	"context"
	"fmt"
)

func (s *State) confirmKubePodRestart(k *kubeWorkspace) {
	row := k.selected
	if !row.CanRestartPod() || k.restartJob.done != nil {
		return
	}
	m := s.messages.Kubernetes
	target := row.Namespace + "/" + row.Name
	profile := k.profile
	s.openForm(formDialog{
		title: m.RestartPod, description: fmt.Sprintf(m.ConfirmRestartPod, target, profile.title()),
		submit: m.RestartPod, danger: true,
		run: func(s *State, _ *formDialog) string {
			if s.kubernetes.active != k || k.selected.Pod != row.Pod || k.restartJob.done != nil {
				return m.RestartTargetChanged
			}
			store := s.secrets.vault
			k.writeNotice = ""
			startKubeJob(&k.restartJob, s.options.Invalidate, func(ctx context.Context) (struct{}, error) {
				client, err := profile.connect(store)
				if err != nil {
					return struct{}{}, err
				}
				if err := client.RestartPod(ctx, row); err != nil {
					return struct{}{}, fmt.Errorf("%s: %w", target, err)
				}
				return struct{}{}, nil
			}, func(struct{}) {
				k.writeNotice = fmt.Sprintf(m.RestartRequested, target)
			})
			return ""
		},
	})
}

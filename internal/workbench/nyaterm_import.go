package workbench

import (
	"context"
	"errors"
	"fmt"

	"octays/internal/sessionimport"
)

func (state *State) promptNyaBackup(path string) {
	m := state.messages.Tools
	title := fmt.Sprintf(m.ImportPickerFmt, "NyaTerm")
	exe := sessionimport.InstalledNyaTerm()
	if exe == "" {
		state.showActionWarning(title, m.NyaDecoderMissing)
		return
	}
	var cancel context.CancelFunc
	state.openForm(formDialog{
		title: title, description: fmt.Sprintf(m.NyaBackupPromptFmt, exe), submit: m.TabbyVaultUnlock,
		cancel: func(*State) {
			if cancel != nil {
				cancel()
			}
		},
		run: func(state *State, form *formDialog) string {
			password := []byte(form.value(0))
			form.set(0, "")
			if len(password) == 0 {
				return m.BackupPassword
			}
			ctx, stop := context.WithCancel(context.Background())
			cancel = stop
			form.submitting = true
			form.description = m.NyaBackupReading
			form.dialogError = ""
			serial, invalidate := state.formSerial, state.options.Invalidate
			go func() {
				defer stop()
				result, err := sessionimport.ReadNyaTermBackup(ctx, exe, path, password)
				clear(password)
				state.aiPostWithInvalidator(func(state *State) {
					if state.modal != modalForm || state.formSerial != serial {
						return
					}
					if err != nil {
						state.form.submitting = false
						state.form.description = fmt.Sprintf(m.NyaBackupPromptFmt, exe)
						state.form.dialogError = m.NyaBackupFailed
						if errors.Is(err, sessionimport.ErrNyaBackupPassword) {
							state.form.dialogError = m.NyaPasswordFailed
						}
						return
					}
					state.closeModal()
					state.prepareSessionImport(sessionimport.NyaTerm, result, false)
				}, invalidate)
			}()
			return ""
		},
	}, formField{label: m.BackupPassword, secure: true})
}

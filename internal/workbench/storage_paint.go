package workbench

import (
	"path"
	"strings"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// The object-storage page, in the workbench page's workspace slot beside its
// sidebar row. Everything here renders itself through the ui components; the
// requests the page starts are in storage.go, and their results land in
// applyStorageResult on the window thread.
//
// The layout follows the file panel's language: a column of accounts on the
// left, a table on the right whose name column grows and whose size and date
// columns are fixed and right-aligned, one row per thing, the selection
// emphasized, the actions icons in one toolbar line.

// storageAccountWidth is the left column of accounts; the browser takes the
// rest. Wide enough for a name and an endpoint under it.
const (
	storageAccountWidth = float32(260)
	storageSizeWidth    = float32(96)
	storageDateWidth    = float32(130)
	storageRowHeight    = float32(40)
)

// storageProviderLabels names the editor's presets the way the page shows
// them; the last one keeps what was typed.
func (state *State) storageProviderLabel(at int) string {
	if at < 0 || at >= len(storageProviders) {
		return ""
	}
	switch storageProviders[at].id {
	case "s3":
		return "Amazon S3"
	case "aliyun":
		return state.messages.Storage.ProviderAliyun
	case "tencent":
		return state.messages.Storage.ProviderTencent
	case "minio":
		return "MinIO"
	}
	return state.messages.Storage.ProviderOther
}

// declareStorageWorkspace declares the object-storage page: its header, then
// the account editor while one is open, and otherwise the account column
// beside the bucket and object browser of the account selected in it.
func (state *State) declareStorageWorkspace(c ui.C) {
	pal, m := state.pal, state.messages.Storage
	storage := &state.storage

	body := ui.Column(c).Fill().PadSides(12, 18, 0, 18)
	body.Children(func() {
		ui.Row(c).MinHeight(58).Gap(10).MarginSides(0, 0, 12, 0).Items(ui.Start).Children(func() {
			ui.Column(c).Grow(1).Gap(3).MarginSides(4, 0, 0, 0).Children(func() {
				ui.Text(c, m.Title).FontSize(18).Weight(gfx.WeightSemibold).Color(pal.text).Ellipsis()
				state.declareCatalogDescription(c, m.Description)
			})
			if storage.editor == nil {
				ui.Button(c, m.Add).Variant(components.ButtonDefault).Hit(hitStorageAdd, m.Add)
			}
		})

		if len(state.storage.accounts) == 0 {
			ui.Text(c, m.Empty).FontSize(15).Weight(gfx.WeightMedium).Color(pal.text).MarginSides(4, 24, 0, 0)
			ui.Text(c, m.EmptySub).FontSize(metrics.FontSizeS).Color(pal.muted).MarginSides(4, 6, 0, 0)
			return
		}
		ui.Row(c).Fill().Gap(14).EllipsisTooltip(true).Children(func() {
			state.declareStorageAccounts(c)
			if storage.bucket == "" {
				state.declareStorageBuckets(c)
			} else {
				state.declareStorageObjects(c)
			}
		})
		state.declareStorageAccountMenu(c)
		state.declareStorageObjectMenu(c)
	})
}

// declareStorageAccountMenu declares the right-click menu of an account row:
// edit and delete, as the row's context answers elsewhere in the app.
func (state *State) declareStorageAccountMenu(c ui.C) {
	menu := &state.storage.accountMenu
	if !menu.open {
		return
	}
	if state.modal != modalNone || state.activeSection != sectionStorage {
		menu.open = false
		return
	}
	if _, ok := state.storage.accountByID(menu.account); !ok {
		menu.open = false
		return
	}
	m := state.messages.Storage
	icon := func(kind uint8) gfx.Icon { return lucideIcons[kind] }
	var rows menuRows
	rows.add(components.ContextMenuItem{ID: hitStorageEdit, Label: m.Edit, Icon: icon(iconPencil)})
	rows.separate()
	rows.add(components.ContextMenuItem{ID: hitStorageDelete, Label: m.Delete, Icon: icon(iconTrash), Variant: components.ContextMenuItemDestructive})
	state.declareRowsMenu(c, &menu.open, menu.at, hitStorageMenuDismiss, &rows, func(id gfx.ID) {
		menu.open = false
		state.clickStoragePage(id)
	})
}

// declareStorageAccounts declares the left column: one row per account, the
// selected one emphasized, with the endpoint under the name in muted small.
func (state *State) declareStorageAccounts(c ui.C) {
	pal := state.pal
	storage := &state.storage
	column := ui.Column(c).Width(storageAccountWidth).Gap(8)
	column.Children(func() {
		scroll := ui.Scroll(c).FillWidth().Grow(1)
		scroll.Children(func() {
			for index, account := range storage.accounts {
				name := account.Name
				variant := components.ButtonGhost
				if account.ID == storage.selected {
					variant = components.ButtonSecondary
				}
				rowID := hitStorageAccount.At(index)
				row := ui.Button(c, name).Variant(variant).Hit(rowID, name)
				row.FillWidth().MinHeight(storageRowHeight + 8).Children(func() {
					ui.Text(c, name).FontSize(13).Weight(gfx.WeightMedium).Color(pal.text).Ellipsis()
					ui.Text(c, account.Endpoint).FontSize(metrics.FontSizeS).Color(pal.muted).Ellipsis()
				})
				state.openStorageAccountMenuOn(c.Canvas(), rowID, account.ID)
			}
		})
	})
}

// declareStorageBuckets declares the bucket table of the connected account.
func (state *State) declareStorageBuckets(c ui.C) {
	pal, m := state.pal, state.messages.Storage
	storage := &state.storage
	column := ui.Column(c).Grow(1).Gap(6)
	column.Children(func() {
		switch {
		case storage.connecting:
			ui.Text(c, m.Connecting).FontSize(metrics.FontSizeS).Color(pal.muted).MarginSides(4, 12, 0, 0)
		case len(storage.buckets) == 0:
			ui.Text(c, m.BucketsEmpty).FontSize(metrics.FontSizeS).Color(pal.muted).MarginSides(4, 12, 0, 0)
		default:
			state.storageTableHead(c, m.ColumnCreated, false)
			scroll := ui.Scroll(c).FillWidth().Grow(1)
			scroll.Children(func() {
				for index, bucket := range storage.buckets {
					name := bucket.Name
					row := ui.Button(c, name).Variant(components.ButtonGhost).Hit(hitStorageBucket.At(index), name)
					row.FillWidth().MinHeight(storageRowHeight).Children(func() {
						ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
							ui.Icon(c, lucideIcons[iconHardDrive]).Color(pal.muted).MarginSides(0, 7, 0, 0)
							ui.Text(c, name).FontSize(13).Color(pal.text).Grow(1).Basis(0).MinWidth(0).Ellipsis()
							ui.Text(c, bucket.Created.Format("2006-01-02")).FontSize(metrics.FontSizeS).
								Color(pal.muted).Width(storageDateWidth).TextEnd()
						})
					})
				}
			})
		}
	})
}

// declareStorageObjects declares the browser of one bucket: the breadcrumb
// line, the actions line, and the table of folders and objects under the
// prefix.
func (state *State) declareStorageObjects(c ui.C) {
	pal, m := state.pal, state.messages.Storage
	storage := &state.storage
	column := ui.Column(c).Grow(1).Gap(6)
	column.Children(func() {
		ui.Row(c).Gap(8).Items(ui.Center).MarginSides(0, 2, 0, 0).Children(func() {
			ui.Button(c, m.Up).Variant(components.ButtonOutline).Hit(hitStorageUp, m.Up)
			ui.Icon(c, lucideIcons[iconHardDrive]).Color(pal.muted)
			ui.Text(c, storage.where()).FontSize(13).Weight(gfx.WeightMedium).Color(pal.text).Grow(1).Basis(0).MinWidth(0).Ellipsis()
			ui.Button(c, m.Upload).Variant(components.ButtonSecondary).Hit(hitStorageUpload, m.Upload)
			ui.Button(c, m.Download).Variant(components.ButtonOutline).Hit(hitStorageDownload, m.Download)
			state.declareStorageIconAction(c, hitStorageRemove, m.RemoveObject, iconTrash)
			state.declareStorageIconAction(c, hitStorageLink, m.Link, iconLink)
		})
		ui.Row(c).Gap(6).Items(ui.Center).MarginSides(0, 2, 0, 2).Children(func() {
			storage.folder.bind()
			ui.TextField(c, &storage.folder.field, m.NewFolder, m.FolderName, ui.WithID(hitStorageField.At(5))).Width(170)
			state.declareStorageIconAction(c, hitStorageFolder, m.NewFolder, iconFolderPlus)
		})
		state.storageTableHead(c, m.ColumnModified, true)
		scroll := ui.Scroll(c).FillWidth().Grow(1)
		scroll.Children(func() {
			switch {
			case storage.listing:
				ui.Text(c, m.Loading).FontSize(metrics.FontSizeS).Color(pal.muted).MarginSides(4, 8, 0, 0)
			case len(storage.objects.Prefixes) == 0 && len(storage.objects.Objects) == 0:
				ui.Text(c, m.ObjectsEmpty).FontSize(metrics.FontSizeS).Color(pal.muted).MarginSides(4, 8, 0, 0)
			default:
				for index, prefix := range storage.objects.Prefixes {
					name := strings.TrimSuffix(strings.TrimPrefix(prefix, storage.prefix), "/")
					selected := storage.prefixRow == prefix && storage.object == ""
					variant := components.ButtonGhost
					if selected {
						variant = components.ButtonSecondary
					}
					rowID := hitStoragePrefix.At(index)
					row := ui.Button(c, name).Variant(variant).Hit(rowID, name)
					row.FillWidth().MinHeight(storageRowHeight).Children(func() {
						ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
							ui.Icon(c, lucideIcons[iconFolderOpen]).Color(pal.muted).MarginSides(0, 7, 0, 0)
							ui.Text(c, name).FontSize(13).Color(pal.text).Grow(1).Basis(0).MinWidth(0).Ellipsis()
							ui.Text(c, "—").FontSize(metrics.FontSizeS).Color(pal.faint).Width(storageSizeWidth).TextEnd()
							ui.Text(c, "").FontSize(metrics.FontSizeS).Width(storageDateWidth)
						})
					})
					state.openStorageObjectMenuOn(c.Canvas(), rowID, true, prefix)
				}
				for index, object := range storage.objects.Objects {
					object := object
					selected := storage.object == object.Key
					variant := components.ButtonGhost
					if selected {
						variant = components.ButtonSecondary
					}
					rowID := hitStorageObject.At(index)
					row := ui.Button(c, object.Key).Variant(variant).Hit(rowID, object.Key)
					row.FillWidth().MinHeight(storageRowHeight).Children(func() {
						ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
							ui.Icon(c, lucideIcons[iconFile]).Color(pal.muted).MarginSides(0, 7, 0, 0)
							ui.Text(c, path.Base(object.Key)).FontSize(13).Color(pal.text).Grow(1).Basis(0).MinWidth(0).Ellipsis()
							ui.Text(c, formatBytes(object.Size)).FontSize(metrics.FontSizeS).
								Color(pal.muted).Width(storageSizeWidth).TextEnd()
							ui.Text(c, object.LastModified.Local().Format("2006-01-02 15:04")).FontSize(metrics.FontSizeS).
								Color(pal.muted).Width(storageDateWidth).TextEnd()
						})
					})
					state.openStorageObjectMenuOn(c.Canvas(), rowID, false, object.Key)
				}
			}
		})
	})
}

// storageTableHead declares the table's column titles, aligned with the rows
// below them. Folders are part of the object table; the bucket table has no
// size column.
func (state *State) storageTableHead(c ui.C, dateTitle string, withSize bool) {
	pal, m := state.pal, state.messages.Storage
	ui.Row(c).FillWidth().MinHeight(24).Items(ui.Center).MarginSides(6, 0, 0, 0).Children(func() {
		ui.Text(c, "").Width(22) // the row icon's place
		ui.Text(c, "").FontSize(metrics.FontSizeS).Grow(1)
		if withSize {
			ui.Text(c, m.ColumnSize).FontSize(metrics.FontSizeS).Color(pal.faint).Width(storageSizeWidth).TextEnd()
		}
		ui.Text(c, dateTitle).FontSize(metrics.FontSizeS).Color(pal.faint).Width(storageDateWidth).TextEnd()
	})
}

// declareStorageIconAction declares one icon-only toolbar action with its
// label as the tooltip.
func (state *State) declareStorageIconAction(c ui.C, id gfx.ID, label string, icon uint8) {
	ui.Button(c, label).Icon(lucideIcons[icon]).IconOnly().Ghost().Size(28, 28).Shrink(0).Tooltip(label).Hit(id, label)
}

// where is the browser's breadcrumb text: the bucket and the prefix.
func (storage *storageUI) where() string {
	if storage.bucket == "" {
		return ""
	}
	if storage.prefix == "" {
		return storage.bucket
	}
	return storage.bucket + " / " + strings.TrimSuffix(storage.prefix, "/")
}

// declareStorageDialog declares the account editor as the window's modal,
// the way the host form is a dialog: the presets, the fields, the switches
// and what the dialog's own Test answered, with Save, Test and Cancel below.
func (state *State) declareStorageDialog(c ui.C) {
	pal, m := state.pal, state.messages.Storage
	editor := state.storage.editor
	if editor == nil {
		state.closeModal()
		return
	}
	title := m.Add
	if _, exists := state.storage.accountByID(editor.account); exists {
		title = m.Edit
	}
	extra := float32(0)
	if editor.testResult != "" || editor.error != "" {
		extra = 24
	}
	if editor.secretHad {
		extra += 20
	}
	const buttonRowHeight = 36
	bodyHeight := 2 + 2*buttonRowHeight + 5*dialogRowHeight(c.Theme()) + extra
	viewport := dialogViewport(c)
	height := dialogContentHeight(c.Canvas(), *c.Theme(), viewport, 560, m.Description, bodyHeight)
	initial := hitStorageField.At(0)
	dialog := ui.Dialog(c, ui.DialogSpec{
		Title: title, Description: m.Description, Width: 560, Height: height, Layer: dialogLayer,
		Scope: dialogScope, CloseID: hitStorageCancel, InitialFocusID: initial,
	})
	dialog.Body(func() {
		column := ui.Scroll(c).Fill().Scrollbars().PadSides(2, 4, 0, 4)
		column.Children(func() {
			ui.Row(c).Height(buttonRowHeight).Gap(3).Children(func() {
				for index := range storageProviders {
					variant := components.ButtonOutline
					if editor.provider == index {
						variant = components.ButtonSecondary
					}
					label := state.storageProviderLabel(index)
					ui.Button(c, label).Variant(variant).Small().Hit(hitStoragePreset.At(index), label)
				}
			})
			state.storageFieldRow(c, m.FieldName, &editor.name, "", 0, ui.MaxLength(displayNameMaxRunes))
			state.storageFieldRow(c, m.FieldEndpoint, &editor.endpoint, "https://s3.example.com", 1)
			state.storageFieldRow(c, m.FieldRegion, &editor.region, "us-east-1", 2)
			state.storageFieldRow(c, m.FieldAccessKey, &editor.accessKey, "AKIA…", 3)
			state.storageFieldRow(c, m.FieldSecret, &editor.secret, "••••••••", 4)
			if editor.secretHad {
				ui.Text(c, m.SecretKept).FontSize(metrics.FontSizeS).Color(pal.muted)
			}
			ui.Row(c).Height(buttonRowHeight).Gap(6).Children(func() {
				pathLabel := m.FieldPathStyle
				if editor.pathStyle {
					pathLabel = "✓ " + pathLabel
				}
				ui.Button(c, pathLabel).Variant(components.ButtonOutline).Small().Hit(hitStorageToggle.At(0), m.FieldPathStyle)
				insecureLabel := m.FieldInsecure
				if editor.insecure {
					insecureLabel = "✓ " + insecureLabel
				}
				ui.Button(c, insecureLabel).Variant(components.ButtonOutline).Small().Hit(hitStorageToggle.At(1), m.FieldInsecure)
			})
			color := pal.danger
			if editor.testResult != "" && !editor.testFailed {
				color = pal.muted
			}
			if editor.error != "" {
				ui.Text(c, editor.error).FontSize(metrics.FontSizeS).Color(pal.danger)
			} else if editor.testResult != "" {
				ui.Text(c, editor.testResult).FontSize(metrics.FontSizeS).Color(color)
			}
		})
	})
	dialog.Footer(func() {
		state.dialogActionFooter(c,
			components.ButtonAction{ID: hitStorageCancel, Label: state.messages.Cancel, Variant: components.ButtonSecondary},
			components.ButtonAction{ID: hitStorageTest, Label: m.Test, Variant: components.ButtonOutline},
			components.ButtonAction{ID: hitStorageSave, Label: m.Save, Variant: components.ButtonDefault},
		)
	})
}

// storageFieldRow declares one labelled input of the editor, binding the
// editor's buffer to the field the first time it is shown. slot is the field's
// hit index, which tests use to type into it.
func (state *State) storageFieldRow(c ui.C, label string, field *storageField, placeholder string, slot int, opts ...ui.Option) {
	field.bind()
	ui.FormField(c, &field.row, label).FillWidth().Height(dialogRowHeight(c.Theme())).Children(func() {
		ui.TextField(c, &field.field, label, placeholder, append(opts, ui.WithID(hitStorageField.At(slot)))...)
	})
}

// declareStorageObjectMenu declares the right-click menu of a file or folder
// row: details always, download and link for a file, delete for both.
func (state *State) declareStorageObjectMenu(c ui.C) {
	menu := &state.storage.objectMenu
	if !menu.open {
		return
	}
	if state.modal != modalNone || state.activeSection != sectionStorage || state.storage.bucket == "" {
		menu.open = false
		return
	}
	m := state.messages.Storage
	icon := func(kind uint8) gfx.Icon { return lucideIcons[kind] }
	var rows menuRows
	rows.add(components.ContextMenuItem{ID: hitStorageDetails, Label: m.Details, Icon: icon(iconInfo)})
	if !menu.folder {
		rows.separate()
		rows.add(components.ContextMenuItem{ID: hitStorageDownload, Label: m.Download, Icon: icon(iconFileDown)})
		rows.add(components.ContextMenuItem{ID: hitStorageLink, Label: m.Link, Icon: icon(iconLink)})
	}
	rows.separate()
	rows.add(components.ContextMenuItem{ID: hitStorageRemove, Label: m.RemoveObject, Icon: icon(iconTrash), Variant: components.ContextMenuItemDestructive})
	state.declareRowsMenu(c, &menu.open, menu.at, hitStorageMenuDismiss, &rows, func(id gfx.ID) {
		menu.open = false
		state.clickStoragePage(id)
	})
}

// declareStorageDetailsDialog declares the details dialog of a file or folder
// row: what the listing knows of it, as the file panel's properties do.
func (state *State) declareStorageDetailsDialog(c ui.C) {
	pal, m := state.pal, state.messages.Storage
	details := state.storage.details
	if details == nil {
		state.closeModal()
		return
	}
	kind := m.DetailsObject
	if details.folder {
		kind = m.DetailsFolder
	}
	type row struct{ label, value string }
	rows := []row{
		{m.FieldName, details.key},
		{m.DetailsKind, kind},
		{m.DetailsBucket, state.storage.bucket},
	}
	if !details.folder {
		rows = append(rows,
			row{m.ColumnSize, formatBytes(details.size)},
			row{m.ColumnModified, details.modified.Local().Format("2006-01-02 15:04:05")},
			row{m.DetailETag, details.etag},
		)
		if details.storageClass != "" {
			rows = append(rows, row{m.DetailStorageClass, details.storageClass})
		}
	} else if at := strings.LastIndex(strings.TrimSuffix(details.key, "/"), "/"); at >= 0 {
		rows = append(rows, row{m.DetailsInside, details.key[:at+1]})
	}
	bodyHeight := float32(len(rows))*26 + 16
	viewport := dialogViewport(c)
	height := dialogContentHeight(c.Canvas(), *c.Theme(), viewport, 480, "", bodyHeight)
	dialog := ui.Dialog(c, ui.DialogSpec{
		Title: m.Details, Width: 480, Height: height, Layer: dialogLayer,
		Scope: dialogScope, CloseID: hitStorageMenuDismiss, InitialFocusID: hitStorageMenuDismiss,
	})
	dialog.Body(func() {
		column := ui.Column(c).FillWidth().PadSides(2, 6, 0, 6).Gap(6)
		column.Children(func() {
			for _, line := range rows {
				line := line
				ui.Row(c).FillWidth().Items(ui.Start).Children(func() {
					ui.Text(c, line.label).FontSize(metrics.FontSizeS).Color(pal.muted).Width(110)
					ui.Text(c, line.value).FontSize(metrics.FontSizeS).Color(pal.text).Grow(1).Basis(0).MinWidth(0).Ellipsis().EllipsisTooltip(true)
				})
			}
		})
	})
	dialog.Footer(func() {
		state.dialogActionFooter(c, components.ButtonAction{ID: hitStorageMenuDismiss, Label: m.Close, Variant: components.ButtonDefault})
	})
}

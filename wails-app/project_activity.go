package main

import "github.com/ipadroid/fleetkite/sdk/store"

func (a *App) ListProjectActivity() ([]store.ProjectActivity, error) {
	return a.sdk.Store().ListProjectActivity()
}
func (a *App) SetProjectPinned(id int64, pinned bool) error {
	return a.sdk.Store().SetProjectPinned(id, pinned)
}

func (a *App) RenameProject(id int64, previous, name string) error {
	return a.sdk.Store().RenameProject(id, previous, name)
}

package api

import (
	"encoding/json"
	"net/http"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/controller"
)

type rollbackRequest struct {
	// ID is the entry of status.history to go back to.
	ID int64 `json:"id"`
	// PauseAutoSync turns automatic sync off first, which a rollback needs: with it on, the newer revision would be
	// synced again at once. Changing the sync policy is a change of the application, so it takes its administrators.
	PauseAutoSync bool `json:"pauseAutoSync"`
}

// rollback syncs an application to an earlier revision of its history. Git is not touched: the application shows
// OutOfSync until Git is fixed or the person turns automatic sync back on.
func (s *Server) rollback(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	ctx := r.Context()
	var body rollbackRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.ID < 1 {
		writeError(w, http.StatusBadRequest, "send the id of the sync to go back to")
		return
	}
	var app gitopsv1alpha1.Application
	key := types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}
	if err := s.Client.Get(ctx, key, &app); err != nil {
		notFoundOrFail(w, err)
		return
	}
	project, err := s.getProject(ctx, app.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return
	}
	envs, err := s.environmentsOf(ctx, &app)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the environments")
		return
	}
	if !s.Authorizer.Allowed(id, project, auth.PermSync, envs...) {
		s.deny(w, id, "roll back", key.String())
		return
	}
	if app.Spec.Source.Builtin != "" {
		writeError(w, http.StatusBadRequest, "software the hub carries cannot be rolled back")
		return
	}
	var target *gitopsv1alpha1.SyncRecord
	for i := range app.Status.History {
		if app.Status.History[i].ID == body.ID {
			target = &app.Status.History[i]
		}
	}
	switch {
	case target == nil:
		writeError(w, http.StatusBadRequest, "the application has no sync with that id in its history")
		return
	case target.Revision == app.Status.Revision:
		writeError(w, http.StatusBadRequest, "the application is already at that revision")
		return
	}

	orig := app.DeepCopy()
	if a := app.Spec.SyncPolicy; a != nil && a.Automated != nil {
		if !body.PauseAutoSync {
			writeError(w, http.StatusConflict, "automatic sync is on and would sync the newer revision again: pause it to roll back")
			return
		}
		if !s.Authorizer.Allowed(id, project, auth.PermAdmin) {
			s.deny(w, id, "pause automatic sync of", key.String())
			return
		}
		app.Spec.SyncPolicy.Automated = nil
	}
	if app.Annotations == nil {
		app.Annotations = map[string]string{}
	}
	app.Annotations[controller.AnnotationSync] = id.Display()
	app.Annotations[controller.AnnotationRollback] = target.Revision
	if err := s.Client.Patch(ctx, &app, client.MergeFrom(orig)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not request the rollback")
		return
	}
	s.audit(r, "Requested the rollback of Application", "application", app.Name, "revision", target.Revision, "pausedAutoSync", body.PauseAutoSync)
	writeJSON(w, http.StatusAccepted, map[string]string{fieldStatus: "requested", "revision": target.Revision, "by": id.Display()})
}

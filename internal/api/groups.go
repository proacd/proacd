package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
)

// A group has no resource of its own: it exists while a user is in it or a project role names it.
// These calls let an administrator of the hub see and change both sides in one place: who is in a
// group, and what the group may do in each project.

type groupAccess struct {
	Namespace    string   `json:"namespace"`
	Project      string   `json:"project"`
	Role         string   `json:"role"`
	Permissions  []string `json:"permissions"`
	Environments []string `json:"environments"`
	// Shared roles name other groups too. They are shown, but only changed in the project.
	Shared bool `json:"shared"`
}

type groupView struct {
	Name    string        `json:"name"`
	Members []string      `json:"members"`
	Access  []groupAccess `json:"access"`
	// Admin groups give administrator access to the hub: they are managed on the command line.
	Admin bool `json:"admin"`
}

type groupGrant struct {
	Namespace    string   `json:"namespace"`
	Project      string   `json:"project"`
	Permissions  []string `json:"permissions"`
	Environments []string `json:"environments"`
}

type groupBody struct {
	Members []string     `json:"members"`
	Access  []groupGrant `json:"access"`
}

func (s *Server) isAdminGroup(name string) bool {
	return s.Authorizer.IsAdmin(auth.Identity{Groups: []string{name}})
}

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "list the groups of") {
		return
	}
	groups, err := s.groupViews(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the groups")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": groups})
}

func (s *Server) groupViews(r *http.Request) ([]groupView, error) {
	var users gitopsv1alpha1.UserList
	if err := s.Client.List(r.Context(), &users, client.InNamespace(s.Namespace)); err != nil {
		return nil, err
	}
	var projects gitopsv1alpha1.ProjectList
	if err := s.Client.List(r.Context(), &projects); err != nil {
		return nil, err
	}
	byName := map[string]*groupView{}
	get := func(name string) *groupView {
		if byName[name] == nil {
			byName[name] = &groupView{Name: name, Members: []string{}, Access: []groupAccess{}, Admin: s.isAdminGroup(name)}
		}
		return byName[name]
	}
	for _, u := range users.Items {
		for _, g := range u.Spec.Groups {
			get(g).Members = append(get(g).Members, u.Name)
		}
	}
	for _, p := range projects.Items {
		for _, role := range p.Spec.Roles {
			for _, g := range role.Groups {
				get(g).Access = append(get(g).Access, groupAccess{
					Namespace: p.Namespace, Project: p.Name, Role: role.Name, Shared: len(role.Groups) > 1,
					Permissions: nonNil(role.Permissions), Environments: nonNil(role.Environments),
				})
			}
		}
	}
	for _, name := range s.Authorizer.AdminGroups {
		get(name)
	}
	out := make([]groupView, 0, len(byName))
	for _, g := range byName {
		slices.Sort(g.Members)
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b groupView) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func nonNil(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// exclusive is the role that belongs to one group alone: named like the group, held by nobody else.
func exclusive(role gitopsv1alpha1.ProjectRole, group string) bool {
	return role.Name == group && len(role.Groups) == 1 && role.Groups[0] == group
}

// putGroup makes the members and the access of a group what the body says, creating the group if it
// is new. Access is kept in one role per project, named like the group. Roles that also name other
// groups are never touched here.
func (s *Server) putGroup(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "change the groups of") {
		return
	}
	var in groupBody
	if !decode(w, r, &in) {
		return
	}
	names, err := cleanGroups([]string{r.PathValue("name")})
	if err != nil || len(names) != 1 {
		writeError(w, http.StatusBadRequest, "the group needs a name")
		return
	}
	group := names[0]
	members, err := cleanGroups(in.Members)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var users gitopsv1alpha1.UserList
	if err := s.Client.List(r.Context(), &users, client.InNamespace(s.Namespace)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the users")
		return
	}
	known := map[string]*gitopsv1alpha1.User{}
	for i := range users.Items {
		known[users.Items[i].Name] = &users.Items[i]
	}
	for _, m := range members {
		if known[m] == nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("the user %q does not exist", m))
			return
		}
	}
	var projects gitopsv1alpha1.ProjectList
	if err := s.Client.List(r.Context(), &projects); err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the projects")
		return
	}
	grants, err := checkGrants(in.Access, projects.Items, group)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Nobody takes themselves out of the administrators.
	me := identity(r)
	if s.isAdminGroup(group) && slices.Contains(me.Groups, group) && !slices.Contains(members, me.Subject) {
		writeError(w, http.StatusConflict, "you cannot take yourself out of an administrator group")
		return
	}

	for name, u := range known {
		has, want := slices.Contains(u.Spec.Groups, group), slices.Contains(members, name)
		switch {
		case want && !has:
			u.Spec.Groups = append(u.Spec.Groups, group)
		case !want && has:
			u.Spec.Groups = slices.DeleteFunc(u.Spec.Groups, func(g string) bool { return g == group })
		default:
			continue
		}
		if len(u.Spec.Groups) > 50 {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("the user %q would be in more than 50 groups", name))
			return
		}
		if err := s.Client.Update(r.Context(), u); err != nil {
			failed(w, err, "the user "+name)
			return
		}
	}
	for i := range projects.Items {
		p := &projects.Items[i]
		if !setGroupRole(p, group, grants[p.Namespace+"/"+p.Name]) {
			continue
		}
		if err := s.Client.Update(r.Context(), p); err != nil {
			failed(w, err, "the project "+p.Name)
			return
		}
	}
	s.audit(r, "Updated group", "group", group, "members", len(members), "projects", len(grants))
	writeJSON(w, http.StatusOK, map[string]string{keyName: group})
}

// checkGrants validates the access asked for and indexes it by project.
func checkGrants(in []groupGrant, projects []gitopsv1alpha1.Project, group string) (map[string]groupGrant, error) {
	out := map[string]groupGrant{}
	for _, g := range in {
		key := g.Namespace + "/" + g.Project
		idx := slices.IndexFunc(projects, func(p gitopsv1alpha1.Project) bool { return p.Namespace == g.Namespace && p.Name == g.Project })
		switch {
		case idx < 0:
			return nil, fmt.Errorf("the project %q does not exist", key)
		case out[key].Project != "":
			return nil, fmt.Errorf("the project %q is listed twice", key)
		case len(g.Permissions) == 0:
			return nil, fmt.Errorf("the access to %q needs at least one permission", key)
		}
		for _, p := range g.Permissions {
			if !slices.Contains(auth.Permissions, p) {
				return nil, fmt.Errorf("unknown permission %q", p)
			}
		}
		for _, role := range projects[idx].Spec.Roles {
			if role.Name == group && !exclusive(role, group) {
				return nil, fmt.Errorf("the project %q has a role named %q that other groups share: rename it there first", key, group)
			}
		}
		out[key] = g
	}
	return out, nil
}

// setGroupRole makes the exclusive role of the group in a project match the grant (none removes it).
// It tells whether the project changed.
func setGroupRole(p *gitopsv1alpha1.Project, group string, grant groupGrant) bool {
	i := slices.IndexFunc(p.Spec.Roles, func(r gitopsv1alpha1.ProjectRole) bool { return exclusive(r, group) })
	if grant.Project == "" {
		if i < 0 {
			return false
		}
		p.Spec.Roles = slices.Delete(p.Spec.Roles, i, i+1)
		return true
	}
	want := gitopsv1alpha1.ProjectRole{Name: group, Groups: []string{group}, Permissions: grant.Permissions}
	if len(grant.Environments) > 0 {
		want.Environments = grant.Environments
	}
	if i < 0 {
		p.Spec.Roles = append(p.Spec.Roles, want)
		return true
	}
	cur := p.Spec.Roles[i]
	if sameStrings(cur.Permissions, want.Permissions) && sameStrings(cur.Environments, want.Environments) {
		return false
	}
	p.Spec.Roles[i] = want
	return true
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "delete groups of") {
		return
	}
	group := r.PathValue("name")
	if s.isAdminGroup(group) {
		writeError(w, http.StatusConflict, "this group gives administrator access to the hub and is managed with the --admin-groups flag")
		return
	}
	if err := s.dropGroup(r, group); err != nil {
		failed(w, err, "the group")
		return
	}
	s.audit(r, "Deleted group", "group", group)
	w.WriteHeader(http.StatusNoContent)
}

// dropGroup takes a group out of every user and every role. A role left with no group is removed.
func (s *Server) dropGroup(r *http.Request, group string) error {
	var users gitopsv1alpha1.UserList
	if err := s.Client.List(r.Context(), &users, client.InNamespace(s.Namespace)); err != nil {
		return err
	}
	for i := range users.Items {
		u := &users.Items[i]
		if !slices.Contains(u.Spec.Groups, group) {
			continue
		}
		u.Spec.Groups = slices.DeleteFunc(u.Spec.Groups, func(g string) bool { return g == group })
		if err := s.Client.Update(r.Context(), u); err != nil {
			return err
		}
	}
	var projects gitopsv1alpha1.ProjectList
	if err := s.Client.List(r.Context(), &projects); err != nil {
		return err
	}
	for i := range projects.Items {
		p := &projects.Items[i]
		changed := false
		roles := p.Spec.Roles[:0:0]
		for _, role := range p.Spec.Roles {
			if slices.Contains(role.Groups, group) {
				changed = true
				role.Groups = slices.DeleteFunc(slices.Clone(role.Groups), func(g string) bool { return g == group })
				if len(role.Groups) == 0 {
					continue
				}
			}
			roles = append(roles, role)
		}
		if !changed {
			continue
		}
		p.Spec.Roles = roles
		if err := s.Client.Update(r.Context(), p); err != nil {
			return err
		}
	}
	return nil
}

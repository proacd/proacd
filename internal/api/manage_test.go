package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/controller"
)

type hub struct {
	srv *httptest.Server
	c   client.Client
	s   *Server
}

// newHub is a hub with an administrator (admin), a project administrator (pam), a developer (dana) and a project, shop.
func newHub(t *testing.T) *hub { return newHubWith(t, nil) }

// newHubWith is newHub with a resolver for the clusters of applications.
func newHubWith(t *testing.T, clusters controller.ClusterResolver) *hub {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := gitopsv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	user := func(name string, groups ...string) []client.Object {
		return []client.Object{
			&gitopsv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: hubNS}, Spec: gitopsv1alpha1.UserSpec{Groups: groups}},
			&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name + "-password", Namespace: hubNS}, Data: map[string][]byte{"password": []byte("pass-" + name + "-1234")}},
		}
	}
	objs := slices.Concat(user("admin", auth.AdminGroup), user("pam", "shop-admins"), user("dana", "shop-devs"), []client.Object{
		&gitopsv1alpha1.Project{
			ObjectMeta: metav1.ObjectMeta{Name: "shop", Namespace: hubNS},
			Spec: gitopsv1alpha1.ProjectSpec{
				SourceRepositories: []string{"shop-config"},
				Destinations:       []gitopsv1alpha1.ProjectDestination{{Cluster: "dev", Namespace: "shop"}},
				Roles: []gitopsv1alpha1.ProjectRole{
					{Name: "owner", Groups: []string{"shop-admins"}, Permissions: []string{"admin"}},
					{Name: "dev", Groups: []string{"shop-devs"}, Permissions: []string{"sync"}},
				},
			},
		},
		&gitopsv1alpha1.Repository{ObjectMeta: metav1.ObjectMeta{Name: "shop-config", Namespace: hubNS}, Spec: gitopsv1alpha1.RepositorySpec{URL: "https://example.com/shop.git", SecretRef: &gitopsv1alpha1.SecretReference{Name: "shop-token"}}},
		&gitopsv1alpha1.Repository{ObjectMeta: metav1.ObjectMeta{Name: "other-config", Namespace: hubNS}, Spec: gitopsv1alpha1.RepositorySpec{URL: "https://example.com/other.git"}},
		&gitopsv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "dev", Namespace: hubNS}},
		&gitopsv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "prod", Namespace: hubNS}},
		&gitopsv1alpha1.Project{ObjectMeta: metav1.ObjectMeta{Name: "secret", Namespace: hubNS}},
		&gitopsv1alpha1.Environment{ObjectMeta: metav1.ObjectMeta{Name: "shop-dev", Namespace: shopNS}, Spec: gitopsv1alpha1.EnvironmentSpec{Project: "shop", Cluster: "dev"}},
		&gitopsv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: shopNS}, Spec: gitopsv1alpha1.ApplicationSpec{Project: "shop"}},
	})
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	local := &auth.Local{Client: c, Namespace: hubNS, Key: bytes.Repeat([]byte("k"), 32), TTL: time.Hour}
	s := &Server{
		Client: c, Verifier: auth.Chain{local}, Local: local, Namespace: hubNS, Clusters: clusters,
		Authorizer: auth.Authorizer{AdminGroups: []string{auth.AdminGroup}},
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &hub{srv: srv, c: c, s: s}
}

func (h *hub) token(t *testing.T, user, password string) string {
	t.Helper()
	code, out, _ := login(t, h.srv, jsonType, `{"username":"`+user+`","password":"`+password+`"}`)
	tok, _ := out["token"].(string)
	if code != http.StatusOK || tok == "" {
		t.Fatalf("sign in as %s: %d %v", user, code, out)
	}
	return tok
}

func (h *hub) as(t *testing.T, user string) string { return h.token(t, user, "pass-"+user+"-1234") }

func (h *hub) do(t *testing.T, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var raw string
	if body != nil {
		b, _ := json.Marshal(body)
		raw = string(b)
	}
	req, _ := http.NewRequest(method, h.srv.URL+path, strings.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", jsonType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAdministratorCreatesAUserWhoCanSignIn(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")

	code, out := h.do(t, "POST", "/api/v1/users", admin, map[string]any{"name": "rita", "displayName": "Rita", "groups": []string{"shop-devs", " ", "shop-devs"}})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	pw, _ := out["password"].(string)
	if len(pw) < auth.MinPasswordLength {
		t.Fatalf("a generated password is returned once: %v", out)
	}
	h.token(t, "rita", pw)

	var u gitopsv1alpha1.User
	if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "rita"}, &u); err != nil {
		t.Fatal(err)
	}
	if len(u.Spec.Groups) != 1 || u.Spec.Groups[0] != "shop-devs" {
		t.Fatalf("groups = %v: blanks and repeats are dropped", u.Spec.Groups)
	}
	var secret corev1.Secret
	if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "rita-password"}, &secret); err != nil {
		t.Fatal(err)
	}
	if len(secret.OwnerReferences) != 1 {
		t.Fatalf("the password Secret goes away with the user: %v", secret.OwnerReferences)
	}

	// A password chosen by the administrator is not sent back.
	code, out = h.do(t, "POST", "/api/v1/users", admin, map[string]any{"name": "sam", "password": "chosen-by-admin"})
	if code != http.StatusCreated || out["password"] != nil {
		t.Fatalf("own password: %d %v", code, out)
	}
	h.token(t, "sam", "chosen-by-admin")
}

func TestCreatingAUserIsRefusedWhenItCannotWork(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	for name, tc := range map[string]struct {
		token string
		body  map[string]any
		want  int
	}{
		"not an administrator":       {h.as(t, "pam"), map[string]any{"name": "x1"}, http.StatusForbidden},
		"a name that is not a label": {admin, map[string]any{"name": "Rita Silva"}, http.StatusBadRequest},
		"a short password":           {admin, map[string]any{"name": "x2", "password": "short"}, http.StatusBadRequest},
		"a user that exists":         {admin, map[string]any{"name": "dana"}, http.StatusConflict},
		"an unknown field":           {admin, map[string]any{"name": "x3", "admin": true}, http.StatusBadRequest},
	} {
		if code, out := h.do(t, "POST", "/api/v1/users", tc.token, tc.body); code != tc.want {
			t.Errorf("%s: status = %d, want %d (%v)", name, code, tc.want, out)
		}
	}
	var list gitopsv1alpha1.UserList
	_ = h.c.List(t.Context(), &list)
	if len(list.Items) != 3 {
		t.Errorf("%d users: a refused request must leave nothing behind", len(list.Items))
	}
}

func TestChangingAndDeletingUsers(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")

	code, _ := h.do(t, "PUT", "/api/v1/users/dana", admin, map[string]any{"displayName": "Dana D", "groups": []string{"shop-release"}, "disabled": false})
	if code != http.StatusOK {
		t.Fatalf("update: %d", code)
	}
	_, me := h.do(t, "GET", "/api/v1/me", h.as(t, "dana"), nil)
	if g := me["identity"].(map[string]any)["groups"].([]any); len(g) != 1 || g[0] != "shop-release" {
		t.Fatalf("groups apply at once: %v", g)
	}

	if code, _ := h.do(t, "PUT", "/api/v1/users/admin", admin, map[string]any{"disabled": true, "groups": []string{auth.AdminGroup}}); code != http.StatusConflict {
		t.Errorf("disabling yourself: %d", code)
	}
	if code, _ := h.do(t, "PUT", "/api/v1/users/admin", admin, map[string]any{"groups": []string{"nobody"}}); code != http.StatusConflict {
		t.Errorf("leaving the administrator groups: %d", code)
	}
	if code, _ := h.do(t, "DELETE", "/api/v1/users/admin", admin, nil); code != http.StatusConflict {
		t.Errorf("deleting yourself: %d", code)
	}
	if code, _ := h.do(t, "DELETE", "/api/v1/users/dana", h.as(t, "pam"), nil); code != http.StatusForbidden {
		t.Errorf("a project administrator deleting a user: %d", code)
	}
	danaToken := h.as(t, "dana")
	if code, _ := h.do(t, "DELETE", "/api/v1/users/dana", admin, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := h.do(t, "GET", "/api/v1/me", danaToken, nil); code != http.StatusUnauthorized {
		t.Errorf("the session of a deleted user: %d", code)
	}
	if code, _ := h.do(t, "DELETE", "/api/v1/users/ghost", admin, nil); code != http.StatusNotFound {
		t.Errorf("deleting a user that does not exist: %d", code)
	}
}

func TestResetPassword(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	old := h.as(t, "dana")

	code, out := h.do(t, "POST", "/api/v1/users/dana/password", admin, nil)
	pw, _ := out["password"].(string)
	if code != http.StatusOK || pw == "" {
		t.Fatalf("reset: %d %v", code, out)
	}
	if code, _ := h.do(t, "GET", "/api/v1/me", old, nil); code != http.StatusUnauthorized {
		t.Errorf("the old session after a new password: %d", code)
	}
	if c, _, _ := login(t, h.srv, jsonType, `{"username":"dana","password":"pass-dana-1234"}`); c != http.StatusUnauthorized {
		t.Errorf("the old password: %d", c)
	}
	h.token(t, "dana", pw)

	if code, _ := h.do(t, "POST", "/api/v1/users/dana/password", admin, map[string]any{"password": "x"}); code != http.StatusBadRequest {
		t.Errorf("a short password: %d", code)
	}
	if code, _ := h.do(t, "POST", "/api/v1/users/dana/password", h.as(t, "pam"), nil); code != http.StatusForbidden {
		t.Errorf("not an administrator: %d", code)
	}

	own := &gitopsv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "ext", Namespace: hubNS}, Spec: gitopsv1alpha1.UserSpec{PasswordSecretRef: &gitopsv1alpha1.SecretReference{Name: "ext-pw"}}}
	if err := h.c.Create(t.Context(), own); err != nil {
		t.Fatal(err)
	}
	if code, _ := h.do(t, "POST", "/api/v1/users/ext/password", admin, nil); code != http.StatusConflict {
		t.Errorf("a password in a Secret the owner manages: %d", code)
	}
}

func TestProjectsAreCreatedByAdministratorsOnly(t *testing.T) {
	h := newHub(t)
	spec := map[string]any{"description": "Payments", "roles": []map[string]any{{"name": "dev", "groups": []string{"pay-devs"}, "permissions": []string{"view", "sync"}}}}
	if code, _ := h.do(t, "POST", "/api/v1/namespaces/"+hubNS+"/projects", h.as(t, "pam"), map[string]any{"name": "pay", "spec": spec}); code != http.StatusForbidden {
		t.Errorf("a project administrator creating a project: %d", code)
	}
	admin := h.as(t, "admin")
	if code, out := h.do(t, "POST", "/api/v1/namespaces/"+hubNS+"/projects", admin, map[string]any{"name": "pay", "spec": spec}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", "/api/v1/namespaces/"+hubNS+"/projects", admin, map[string]any{"name": "pay", "spec": spec}); code != http.StatusConflict {
		t.Errorf("a project that exists: %d", code)
	}
	for name, roles := range map[string][]map[string]any{
		"a role nobody holds":        {{"name": "r", "permissions": []string{"view"}}},
		"a role that can do nothing": {{"name": "r", "groups": []string{"g"}}},
		"an unknown permission":      {{"name": "r", "groups": []string{"g"}, "permissions": []string{"destroy"}}},
		"the same role twice":        {{"name": "r", "groups": []string{"g"}, "permissions": []string{"view"}}, {"name": "r", "groups": []string{"g"}, "permissions": []string{"view"}}},
	} {
		if code, _ := h.do(t, "POST", "/api/v1/namespaces/"+hubNS+"/projects", admin, map[string]any{"name": "bad", "spec": map[string]any{"roles": roles}}); code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, code)
		}
	}
}

func TestProjectAdministratorsManageRolesButNotDestinations(t *testing.T) {
	h := newHub(t)
	pam, admin := h.as(t, "pam"), h.as(t, "admin")
	roles := []map[string]any{
		{"name": "owner", "groups": []string{"shop-admins"}, "permissions": []string{"admin"}},
		{"name": "dev", "groups": []string{"shop-devs", "interns"}, "permissions": []string{"sync"}},
	}
	spec := func(dest string) map[string]any {
		return map[string]any{"sourceRepositories": []string{"shop-config"}, "roles": roles, "destinations": []map[string]any{{"cluster": dest, "namespace": "shop"}}}
	}
	path := "/api/v1/namespaces/" + hubNS + "/projects/shop"

	if code, out := h.do(t, "PUT", path, pam, map[string]any{"spec": spec("dev")}); code != http.StatusOK {
		t.Fatalf("a project administrator changing roles: %d %v", code, out)
	}
	_, me := h.do(t, "GET", "/api/v1/me", h.as(t, "dana"), nil)
	if len(me["projects"].([]any)) != 1 {
		t.Fatalf("dana keeps her role: %v", me)
	}
	if code, _ := h.do(t, "PUT", path, pam, map[string]any{"spec": spec("prod")}); code != http.StatusForbidden {
		t.Errorf("a project administrator changing destinations: %d", code)
	}
	if code, _ := h.do(t, "PUT", path, admin, map[string]any{"spec": spec("prod")}); code != http.StatusOK {
		t.Errorf("an administrator changing destinations: %d", code)
	}
	if code, _ := h.do(t, "PUT", path, h.as(t, "dana"), map[string]any{"spec": spec("dev")}); code != http.StatusForbidden {
		t.Errorf("a developer changing the project: %d", code)
	}
	if code, _ := h.do(t, "PUT", "/api/v1/namespaces/"+hubNS+"/projects/secret", pam, map[string]any{"spec": map[string]any{}}); code != http.StatusNotFound {
		t.Errorf("a project the caller cannot see: %d", code)
	}
	if code, _ := h.do(t, "PUT", path, admin, map[string]any{"spec": spec("dev"), "resourceVersion": "1"}); code != http.StatusConflict {
		t.Errorf("a stale version: %d", code)
	}
}

func TestDeletingProjects(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	if code, out := h.do(t, "DELETE", "/api/v1/namespaces/"+hubNS+"/projects/shop", admin, nil); code != http.StatusConflict || !strings.Contains(out["error"].(string), "web") {
		t.Errorf("a project that applications use: %d %v", code, out)
	}
	if code, _ := h.do(t, "DELETE", "/api/v1/namespaces/"+hubNS+"/projects/secret", h.as(t, "pam"), nil); code != http.StatusForbidden {
		t.Errorf("a project administrator deleting a project: %d", code)
	}
	if code, _ := h.do(t, "DELETE", "/api/v1/namespaces/"+hubNS+"/projects/secret", admin, nil); code != http.StatusNoContent {
		t.Errorf("an unused project: %d", code)
	}
}

func TestEnvironmentsOfVisibleProjects(t *testing.T) {
	h := newHub(t)
	_, out := h.do(t, "GET", "/api/v1/environments", h.as(t, "dana"), nil)
	if items := out["items"].([]any); len(items) != 1 {
		t.Fatalf("dana sees the environments of shop: %v", items)
	}
	h2 := newHub(t)
	if err := h2.c.Create(t.Context(), &gitopsv1alpha1.Environment{ObjectMeta: metav1.ObjectMeta{Name: "hidden", Namespace: shopNS}, Spec: gitopsv1alpha1.EnvironmentSpec{Project: "secret"}}); err != nil {
		t.Fatal(err)
	}
	_, out = h2.do(t, "GET", "/api/v1/environments", h2.as(t, "dana"), nil)
	if items := out["items"].([]any); len(items) != 1 {
		t.Fatalf("an environment of a project the caller cannot view is hidden: %v", items)
	}
}

func TestGroupsListMembersAndAccess(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	if code, _ := h.do(t, "GET", "/api/v1/groups", h.as(t, "pam"), nil); code != http.StatusForbidden {
		t.Errorf("not an administrator: %d", code)
	}
	_, out := h.do(t, "GET", "/api/v1/groups", admin, nil)
	found := map[string]map[string]any{}
	for _, g := range out["items"].([]any) {
		m := g.(map[string]any)
		found[m["name"].(string)] = m
	}
	if g := found["shop-devs"]; g == nil || len(g["members"].([]any)) != 1 || len(g["access"].([]any)) != 1 {
		t.Fatalf("shop-devs = %v: dana is a member and the dev role gives it access", g)
	}
	if found[auth.AdminGroup]["admin"] != true {
		t.Errorf("the administrator group is marked: %v", found[auth.AdminGroup])
	}

	// A new group, with a member and access to a project.
	body := map[string]any{"members": []string{"dana"}, "access": []map[string]any{{"namespace": hubNS, "project": "shop", "permissions": []string{"approve"}, "environments": []string{"shop-dev"}}}}
	if code, out := h.do(t, "PUT", "/api/v1/groups/release", admin, body); code != http.StatusOK {
		t.Fatalf("create group: %d %v", code, out)
	}
	var shop gitopsv1alpha1.Project
	_ = h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "shop"}, &shop)
	var role *gitopsv1alpha1.ProjectRole
	for i := range shop.Spec.Roles {
		if shop.Spec.Roles[i].Name == "release" {
			role = &shop.Spec.Roles[i]
		}
	}
	if role == nil || len(role.Groups) != 1 || role.Permissions[0] != "approve" || role.Environments[0] != "shop-dev" {
		t.Fatalf("role = %+v", role)
	}
	if len(shop.Spec.Roles) != 3 {
		t.Errorf("the other roles stay: %d", len(shop.Spec.Roles))
	}
	var dana gitopsv1alpha1.User
	_ = h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "dana"}, &dana)
	if !slices.Contains(dana.Spec.Groups, "release") || !slices.Contains(dana.Spec.Groups, "shop-devs") {
		t.Errorf("dana's groups = %v", dana.Spec.Groups)
	}

	// Taking the members and the access away leaves nothing behind.
	if code, _ := h.do(t, "PUT", "/api/v1/groups/release", admin, map[string]any{"members": []string{}, "access": []any{}}); code != http.StatusOK {
		t.Fatal("empty the group")
	}
	_ = h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "shop"}, &shop)
	_ = h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "dana"}, &dana)
	if len(shop.Spec.Roles) != 2 || slices.Contains(dana.Spec.Groups, "release") {
		t.Errorf("roles = %v, groups = %v", shop.Spec.Roles, dana.Spec.Groups)
	}
}

func TestGroupChangesAreChecked(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	put := func(name string, body map[string]any) int {
		code, _ := h.do(t, "PUT", "/api/v1/groups/"+name, admin, body)
		return code
	}
	if c := put("g", map[string]any{"members": []string{"ghost"}}); c != http.StatusBadRequest {
		t.Errorf("a member that does not exist: %d", c)
	}
	grant := func(p ...string) map[string]any {
		return map[string]any{"access": []map[string]any{{"namespace": hubNS, "project": "shop", "permissions": p}}}
	}
	if c := put("g", grant()); c != http.StatusBadRequest {
		t.Errorf("access without permissions: %d", c)
	}
	if c := put("g", grant("destroy")); c != http.StatusBadRequest {
		t.Errorf("an unknown permission: %d", c)
	}
	if c := put("g", map[string]any{"access": []map[string]any{{"namespace": hubNS, "project": "nope", "permissions": []string{"view"}}}}); c != http.StatusBadRequest {
		t.Errorf("a project that does not exist: %d", c)
	}
	// "dev" is a role of shop that only shop-devs holds; a group called dev would collide with it
	// only if it were shared. Here it is exclusive to another group, so the name is taken.
	if c := put("dev", grant("view")); c != http.StatusBadRequest {
		t.Errorf("a role name that another group owns: %d", c)
	}
	if c := put(auth.AdminGroup, map[string]any{"members": []string{"pam"}}); c != http.StatusConflict {
		t.Errorf("taking yourself out of the administrators: %d", c)
	}
}

func TestDeletingAGroup(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	if code, _ := h.do(t, "DELETE", "/api/v1/groups/"+auth.AdminGroup, admin, nil); code != http.StatusConflict {
		t.Errorf("an administrator group: %d", code)
	}
	if code, _ := h.do(t, "DELETE", "/api/v1/groups/shop-devs", h.as(t, "pam"), nil); code != http.StatusForbidden {
		t.Errorf("not an administrator: %d", code)
	}
	if code, _ := h.do(t, "DELETE", "/api/v1/groups/shop-devs", admin, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	var shop gitopsv1alpha1.Project
	_ = h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "shop"}, &shop)
	var dana gitopsv1alpha1.User
	_ = h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "dana"}, &dana)
	if len(shop.Spec.Roles) != 1 || len(dana.Spec.Groups) != 0 {
		t.Errorf("a role nobody holds is removed and the member is out: %v %v", shop.Spec.Roles, dana.Spec.Groups)
	}
}

func TestProjectsHaveANamespaceOfTheirOwn(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	projects := "/api/v1/namespaces/" + hubNS + "/projects"

	if code, out := h.do(t, "POST", projects, admin, map[string]any{"name": "pay", "spec": map[string]any{}}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	var ns corev1.Namespace
	if err := h.c.Get(t.Context(), types.NamespacedName{Name: "proj-pay"}, &ns); err != nil || ns.Labels[controller.LabelProject] != "pay" {
		t.Fatalf("the namespace of the project: %v %v", err, ns.Labels)
	}

	// What a project holds goes to its own namespace, and to no other.
	body := shopApp("web-2")
	if code, out := h.do(t, "POST", "/api/v1/namespaces/"+hubNS+"/applications", admin, body); code != http.StatusBadRequest || !strings.Contains(toJSON(out), "live in the namespace proj-shop") {
		t.Fatalf("an application in the namespace of the hub: %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", "/api/v1/namespaces/proj-pay/applications", admin, body); code != http.StatusBadRequest {
		t.Fatalf("an application of shop in the namespace of pay: %d", code)
	}

	// The name has to leave room for the prefix.
	long := strings.Repeat("a", controller.MaxProjectNameLength+1)
	if code, _ := h.do(t, "POST", projects, admin, map[string]any{"name": long, "spec": map[string]any{}}); code != http.StatusBadRequest {
		t.Fatalf("a name that is too long: %d", code)
	}

	// A namespace that someone else made is not taken over.
	if err := h.c.Create(t.Context(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "proj-ops"}}); err != nil {
		t.Fatal(err)
	}
	if code, _ := h.do(t, "POST", projects, admin, map[string]any{"name": "ops", "spec": map[string]any{}}); code != http.StatusConflict {
		t.Fatalf("a namespace of someone else: %d", code)
	}

	// Deleting the project takes its namespace with it.
	if code, _ := h.do(t, "DELETE", projects+"/pay", admin, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if err := h.c.Get(t.Context(), types.NamespacedName{Name: "proj-pay"}, &ns); err == nil {
		t.Fatal("the namespace of the deleted project is still there")
	}
}

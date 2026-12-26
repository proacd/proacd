package api

import (
	"net/http"
	"net/mail"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/notify"
)

// channelSecretSuffix names the Secret the hub keeps for the token of a channel.
const channelSecretSuffix = "-notification-credential"

type channelBody struct {
	Name          string   `json:"name,omitempty"`
	Type          string   `json:"type"`
	Language      string   `json:"language"`
	Projects      []string `json:"projects"`
	ClusterAlerts bool     `json:"clusterAlerts"`
	ChatID        string   `json:"chatID,omitempty"`
	From          string   `json:"from,omitempty"`
	To            []string `json:"to,omitempty"`
	// Token is only written: the hub never sends it back.
	Token string `json:"token,omitempty"`
}

type channelView struct {
	channelBody
	LastSentAt *metav1.Time `json:"lastSentAt,omitempty"`
	LastError  string       `json:"lastError,omitempty"`
}

func viewOfChannel(ch *gitopsv1alpha1.NotificationChannel) channelView {
	return channelView{
		channelBody: channelBody{
			Name: ch.Name, Type: ch.Spec.Type, Language: ch.Spec.Language, Projects: append([]string{}, ch.Spec.Projects...),
			ClusterAlerts: ch.Spec.ClusterAlerts, ChatID: ch.Spec.ChatID, From: ch.Spec.From, To: ch.Spec.To,
		},
		LastSentAt: ch.Status.LastSentAt, LastError: ch.Status.LastError,
	}
}

// listChannels gives the administrators of the hub every channel. Those of a project see the names and kinds of the
// ones they may use: who receives them and how they are doing is not theirs.
func (s *Server) listChannels(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	admin := s.Authorizer.IsAdmin(id)
	mine := map[string]bool{}
	if !admin {
		projects, err := s.projectsByKey(r)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not list projects")
			return
		}
		for _, p := range projects {
			if s.Authorizer.Allowed(id, p, auth.PermAdmin) {
				mine[p.Name] = true
			}
		}
	}
	var list gitopsv1alpha1.NotificationChannelList
	if err := s.Client.List(r.Context(), &list, client.InNamespace(s.Namespace)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list notification channels")
		return
	}
	items := []channelView{}
	for i := range list.Items {
		v := viewOfChannel(&list.Items[i])
		if !admin {
			allowed := slices.DeleteFunc(v.Projects, func(p string) bool { return !mine[p] })
			if len(allowed) == 0 {
				continue
			}
			v = channelView{channelBody: channelBody{Name: v.Name, Type: v.Type, Language: v.Language, Projects: allowed}}
		}
		items = append(items, v)
	}
	slices.SortFunc(items, func(a, b channelView) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{keyItems: items})
}

// channelSpec checks what was typed about a channel and keeps only what its kind uses.
func channelSpec(in *channelBody) (gitopsv1alpha1.NotificationChannelSpec, error) {
	spec := gitopsv1alpha1.NotificationChannelSpec{
		Type: in.Type, Language: in.Language, Projects: unique(in.Projects), ClusterAlerts: in.ClusterAlerts,
	}
	if spec.Language == "" {
		spec.Language = "en"
	}
	if !slices.Contains([]string{"en", "pt-BR", "es"}, spec.Language) {
		return spec, &fieldError{"the language is en, pt-BR or es"}
	}
	in.Token = strings.TrimSpace(in.Token)
	if len(in.Token) > maxTokenLength {
		return spec, &fieldError{"the token is too long"}
	}
	switch in.Type {
	case gitopsv1alpha1.ChannelSlack:
		if in.Token != "" {
			if err := notify.CheckSlackWebhook(in.Token); err != nil {
				return spec, &fieldError{err.Error()}
			}
		}
	case gitopsv1alpha1.ChannelTelegram:
		spec.ChatID = strings.TrimSpace(in.ChatID)
		if spec.ChatID == "" {
			return spec, &fieldError{"give the chat that receives the messages"}
		}
	case gitopsv1alpha1.ChannelEmail:
		spec.From, spec.To = strings.TrimSpace(in.From), unique(in.To)
		if _, err := mail.ParseAddress(spec.From); err != nil {
			return spec, &fieldError{"the sender must be an email address"}
		}
		if len(spec.To) == 0 || len(spec.To) > 50 {
			return spec, &fieldError{"give from 1 to 50 addresses to receive the email"}
		}
		for _, to := range spec.To {
			if _, err := mail.ParseAddress(to); err != nil {
				return spec, &fieldError{to + " is not an email address"}
			}
		}
	default:
		return spec, &fieldError{"the type is slack, telegram or email"}
	}
	return spec, nil
}

func unique(values []string) []string {
	out := []string{}
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "create notification channels in") {
		return
	}
	var in channelBody
	if !decode(w, r, &in) {
		return
	}
	if errs := validation.IsDNS1123Label(in.Name); len(errs) > 0 {
		writeError(w, http.StatusBadRequest, "the channel name must be lowercase letters, digits and dashes: "+errs[0])
		return
	}
	spec, err := channelSpec(&in)
	if err != nil {
		s.rejected(w, err)
		return
	}
	if in.Token == "" {
		writeError(w, http.StatusBadRequest, "give the token of the channel")
		return
	}
	spec.SecretRef = gitopsv1alpha1.SecretReference{Name: in.Name + channelSecretSuffix}
	ch := &gitopsv1alpha1.NotificationChannel{ObjectMeta: metav1.ObjectMeta{Name: in.Name, Namespace: s.Namespace}, Spec: spec}
	if err := s.Client.Create(r.Context(), ch); err != nil {
		failed(w, err, "the channel")
		return
	}
	if err := s.saveChannelToken(r, ch, in.Token); err != nil {
		_ = s.Client.Delete(r.Context(), ch)
		s.rejected(w, err)
		return
	}
	s.audit(r, "Created NotificationChannel", "channel", ch.Name)
	writeJSON(w, http.StatusCreated, viewOfChannel(ch))
}

func (s *Server) getChannel(w http.ResponseWriter, r *http.Request) *gitopsv1alpha1.NotificationChannel {
	var ch gitopsv1alpha1.NotificationChannel
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: s.Namespace, Name: r.PathValue("name")}, &ch); err != nil {
		notFoundOrFail(w, err)
		return nil
	}
	return &ch
}

func (s *Server) updateChannel(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "change notification channels in") {
		return
	}
	var in channelBody
	if !decode(w, r, &in) {
		return
	}
	ch := s.getChannel(w, r)
	if ch == nil {
		return
	}
	spec, err := channelSpec(&in)
	if err != nil {
		s.rejected(w, err)
		return
	}
	// The token of one service means nothing to another.
	if in.Token == "" && spec.Type != ch.Spec.Type {
		writeError(w, http.StatusBadRequest, "type the token again to change the kind of channel")
		return
	}
	spec.SecretRef = ch.Spec.SecretRef
	if in.Token != "" {
		spec.SecretRef = gitopsv1alpha1.SecretReference{Name: ch.Name + channelSecretSuffix}
		if err := s.saveChannelToken(r, ch, in.Token); err != nil {
			s.rejected(w, err)
			return
		}
	}
	ch.Spec = spec
	if err := s.Client.Update(r.Context(), ch); err != nil {
		failed(w, err, "the channel")
		return
	}
	s.audit(r, "Updated NotificationChannel", "channel", ch.Name)
	writeJSON(w, http.StatusOK, viewOfChannel(ch))
}

// saveChannelToken writes the Secret of a channel, never over one the hub did not make.
func (s *Server) saveChannelToken(r *http.Request, ch *gitopsv1alpha1.NotificationChannel, token string) error {
	name := types.NamespacedName{Namespace: ch.Namespace, Name: ch.Name + channelSecretSuffix}
	data := map[string][]byte{notify.SecretKey: []byte(token)}
	var secret corev1.Secret
	err := s.Client.Get(r.Context(), name, &secret)
	switch {
	case apierrors.IsNotFound(err):
		secret = corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: name.Namespace, Name: name.Name}, Data: data}
		if err := controllerutil.SetControllerReference(ch, &secret, s.Client.Scheme()); err != nil {
			return err
		}
		return s.Client.Create(r.Context(), &secret)
	case err != nil:
		return err
	case !metav1.IsControlledBy(&secret, ch):
		return &fieldError{"there is already a Secret " + secret.Name + " that this channel does not own"}
	}
	secret.Data = data
	return s.Client.Update(r.Context(), &secret)
}

func (s *Server) deleteChannel(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "delete notification channels in") {
		return
	}
	ch := gitopsv1alpha1.NotificationChannel{ObjectMeta: metav1.ObjectMeta{Namespace: s.Namespace, Name: r.PathValue("name")}}
	if err := s.Client.Delete(r.Context(), &ch); err != nil {
		notFoundOrFail(w, err)
		return
	}
	s.audit(r, "Deleted NotificationChannel", "channel", ch.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testChannel(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "test notification channels in") {
		return
	}
	ch := s.getChannel(w, r)
	if ch == nil {
		return
	}
	sender := s.Notifier
	if sender == nil {
		sender = notify.NewSender()
	}
	message := notify.Event{Kind: notify.Test, Name: ch.Name}.Message(ch.Spec.Language, "")
	if err := notify.Deliver(r.Context(), s.Client, sender, ch, message); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.audit(r, "Tested NotificationChannel", "channel", ch.Name)
	w.WriteHeader(http.StatusNoContent)
}

// updateProjectNotifications is how those who administer a project choose what each channel is told.
func (s *Server) updateProjectNotifications(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	var in struct {
		Notifications []gitopsv1alpha1.ProjectNotification `json:"notifications"`
	}
	if !decode(w, r, &in) {
		return
	}
	project, err := s.getProject(r.Context(), r.PathValue("name"))
	if apierrors.IsNotFound(err) || (err == nil && (project == nil || !s.holdsSomewhere(id, project, auth.PermView))) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return
	}
	if !s.Authorizer.Allowed(id, project, auth.PermAdmin) {
		s.deny(w, id, "change", project.Name)
		return
	}
	var list gitopsv1alpha1.NotificationChannelList
	if err := s.Client.List(r.Context(), &list, client.InNamespace(s.Namespace)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list notification channels")
		return
	}
	allowed := map[string]bool{}
	for i := range list.Items {
		allowed[list.Items[i].Name] = slices.Contains(list.Items[i].Spec.Projects, project.Name)
	}
	events := []string{gitopsv1alpha1.EventApproval, gitopsv1alpha1.EventFailure, gitopsv1alpha1.EventDeployed}
	chosen := []gitopsv1alpha1.ProjectNotification{}
	seen := map[string]bool{}
	for _, n := range in.Notifications {
		if !allowed[n.Channel] || seen[n.Channel] {
			writeError(w, http.StatusBadRequest, "the channel "+n.Channel+" is not one this project may use, or is given twice")
			return
		}
		seen[n.Channel] = true
		n.Events = unique(n.Events)
		if slices.ContainsFunc(n.Events, func(e string) bool { return !slices.Contains(events, e) }) {
			writeError(w, http.StatusBadRequest, "the events are approval, failure and deployed")
			return
		}
		if len(n.Events) > 0 {
			chosen = append(chosen, n)
		}
	}
	project.Spec.Notifications = chosen
	if err := s.Client.Update(r.Context(), project); err != nil {
		failed(w, err, "the project")
		return
	}
	s.audit(r, "Updated the notifications of a Project", "project", project.Name)
	writeJSON(w, http.StatusOK, map[string]any{"notifications": chosen})
}

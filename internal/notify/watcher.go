package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

const (
	// stateName is the ConfigMap that remembers what was already told, so a restart tells nothing twice.
	stateName = "proacd-notification-state"
	stateKey  = "state.json"
	interval  = 15 * time.Second
	// settle is how many looks in a row something must be wrong before it is told: one bad moment is not news.
	settle    = 2
	ok        = "ok"
	failing   = "failing"
	maxDetail = 300
)

// Watcher looks at applications, pipelines and clusters, and tells the channels what changed.
type Watcher struct {
	Client client.Client
	// Reader reads the ConfigMap of what was seen without keeping every ConfigMap of the cluster in memory.
	// The Role of the leader election already lets the hub write it in its namespace.
	Reader client.Reader
	Sender *Sender
	// Namespace is where projects, clusters and channels live.
	Namespace string
	// URL is the address people use to reach the hub, for the links of the messages.
	URL string

	strikes map[string]int
}

// +kubebuilder:rbac:groups=gitops.proacd.io,resources=notificationchannels,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=notificationchannels/status,verbs=get;update;patch

// Start looks at the hub until the context ends. Only the leader runs it.
func (w *Watcher) Start(ctx context.Context) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := w.Look(ctx); err != nil {
				logf.FromContext(ctx).Error(err, "Could not look for notifications")
			}
		}
	}
}

// look is one pass over the hub.
type look struct {
	before, after map[string]string
	// first means nothing was remembered yet: what is found is only recorded.
	first  bool
	events []projectEvent
}

type projectEvent struct {
	// project is empty for what concerns the hub, such as a cluster.
	project, subscription string
	event                 Event
}

func (l *look) add(project, subscription string, e Event) {
	if !l.first {
		l.events = append(l.events, projectEvent{project, subscription, e})
	}
}

// Look compares the hub with what was last seen, remembers it, and sends what changed.
func (w *Watcher) Look(ctx context.Context) error {
	if w.strikes == nil {
		w.strikes = map[string]int{}
	}
	var state corev1.ConfigMap
	reader := w.Reader
	if reader == nil {
		reader = w.Client
	}
	err := reader.Get(ctx, types.NamespacedName{Namespace: w.Namespace, Name: stateName}, &state)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	l := &look{before: map[string]string{}, after: map[string]string{}, first: err != nil}
	if !l.first {
		if err := json.Unmarshal([]byte(state.Data[stateKey]), &l.before); err != nil {
			l.first = true
		}
	}

	var clusters gitopsv1alpha1.ClusterList
	var apps gitopsv1alpha1.ApplicationList
	var pipelines gitopsv1alpha1.PipelineList
	for _, list := range []client.ObjectList{&clusters, &apps, &pipelines} {
		if err := w.Client.List(ctx, list); err != nil {
			return err
		}
	}
	for i := range clusters.Items {
		w.cluster(l, &clusters.Items[i])
	}
	for i := range apps.Items {
		w.application(l, &apps.Items[i])
	}
	for i := range pipelines.Items {
		w.pipeline(l, &pipelines.Items[i])
	}

	// Remembered before sending: a message may be lost, but is never repeated every few seconds.
	if l.first || !maps.Equal(l.before, l.after) {
		data, err := json.Marshal(l.after)
		if err != nil {
			return err
		}
		exists := state.Name != ""
		state.Data = map[string]string{stateKey: string(data)}
		if exists {
			err = w.Client.Update(ctx, &state)
		} else {
			state.ObjectMeta = metav1.ObjectMeta{Namespace: w.Namespace, Name: stateName}
			err = w.Client.Create(ctx, &state)
		}
		if err != nil {
			return fmt.Errorf("remembering what was seen: %w", err)
		}
	}
	return w.deliver(ctx, l.events)
}

// health remembers whether something works, and says when that changes. A state that is neither keeps what was.
func (w *Watcher) health(l *look, key string, bad, good bool, onBad, onGood func()) {
	was := l.before[key]
	l.after[key] = was
	switch {
	case bad:
		w.strikes[key]++
		if was != failing && w.strikes[key] >= settle {
			l.after[key] = failing
			onBad()
		}
	case good:
		delete(w.strikes, key)
		l.after[key] = ok
		if was == failing {
			onGood()
		}
	default:
		delete(w.strikes, key)
	}
}

func (w *Watcher) cluster(l *look, c *gitopsv1alpha1.Cluster) {
	event := func(kind Kind) Event { return Event{Kind: kind, Name: c.Name, Path: "/clusters"} }
	key := "cluster/" + c.Name
	// A cluster that never connected is not one that disconnected.
	lost := !c.Status.Connected && l.before[key] != ""
	w.health(l, key, lost, c.Status.Connected,
		func() { l.add("", "", event(AgentLost)) },
		func() { l.add("", "", event(AgentBack)) })
}

func (w *Watcher) application(l *look, a *gitopsv1alpha1.Application) {
	id := a.Namespace + "/" + a.Name
	event := func(kind Kind, detail, version string) Event {
		return Event{
			Kind: kind, Name: a.Name, Detail: short(detail), Version: version, Path: "/applications/" + id,
			Project: a.Spec.Project, Cluster: a.Spec.Destination.Cluster, Namespace: a.Spec.Destination.Namespace,
		}
	}
	ready := meta.FindStatusCondition(a.Status.Conditions, "Ready")
	// An unreachable cluster is told once, for the cluster, and not for each of its applications.
	broken := ready != nil && ready.Status == metav1.ConditionFalse && ready.Reason != "ClusterUnavailable"
	degraded := a.Status.HealthStatus == "Degraded"
	healthy := ready != nil && ready.Status == metav1.ConditionTrue && a.Status.HealthStatus == "Healthy" && a.Status.SyncStatus == "Synced"
	detail := ""
	if broken {
		detail = ready.Message
	}
	w.health(l, "app/"+id, broken || degraded, healthy,
		func() { l.add(a.Spec.Project, gitopsv1alpha1.EventFailure, event(AppFailing, detail, "")) },
		func() { l.add(a.Spec.Project, gitopsv1alpha1.EventFailure, event(AppRecovered, "", "")) })

	key := "deployed/" + id
	l.after[key] = l.before[key]
	if version := versionOf(a); healthy && version != "" && version != l.before[key] {
		l.after[key] = version
		l.add(a.Spec.Project, gitopsv1alpha1.EventDeployed, event(Deployed, "", version))
	}
}

// versionOf is what an application runs: the tags of its images or, without images, the revision.
func versionOf(a *gitopsv1alpha1.Application) string {
	var tags []string
	for _, image := range a.Status.Images {
		name := image[strings.LastIndex(image, "/")+1:]
		if i := strings.LastIndexAny(name, ":@"); i >= 0 {
			name = name[i+1:]
		}
		if !slices.Contains(tags, name) {
			tags = append(tags, name)
		}
	}
	if len(tags) > 0 {
		slices.Sort(tags)
		return strings.Join(tags, ", ")
	}
	return a.Status.Revision[:min(len(a.Status.Revision), 7)]
}

func (w *Watcher) pipeline(l *look, p *gitopsv1alpha1.Pipeline) {
	id := p.Namespace + "/" + p.Name
	path := "/pipelines#" + id
	for _, stage := range p.Status.Stages {
		key := "approval/" + id + "/" + stage.Name
		l.after[key] = l.before[key]
		if stage.Phase == "WaitingApproval" && stage.Revision != l.before[key] {
			l.after[key] = stage.Revision
			l.add(p.Spec.Project, gitopsv1alpha1.EventApproval, Event{
				Kind: WaitingApproval, Name: p.Name, Stage: stage.Name, Version: stage.Revision[:min(len(stage.Revision), 40)], Path: path,
				Project: p.Spec.Project,
			})
		}
	}
	ready := meta.FindStatusCondition(p.Status.Conditions, "Ready")
	broken := ready != nil && ready.Status == metav1.ConditionFalse
	detail := ""
	if broken {
		detail = ready.Message
	}
	w.health(l, "pipeline/"+id, broken, ready != nil && !broken,
		func() {
			l.add(p.Spec.Project, gitopsv1alpha1.EventFailure, Event{Kind: PipelineFailing, Name: p.Name, Detail: short(detail), Path: path, Project: p.Spec.Project})
		},
		func() {
			l.add(p.Spec.Project, gitopsv1alpha1.EventFailure, Event{Kind: PipelineOK, Name: p.Name, Path: path, Project: p.Spec.Project})
		})
}

func short(text string) string {
	if r := []rune(text); len(r) > maxDetail {
		return string(r[:maxDetail]) + "…"
	}
	return text
}

// deliver sends each event to the channels that the project chose and that allow the project.
func (w *Watcher) deliver(ctx context.Context, events []projectEvent) error {
	if len(events) == 0 {
		return nil
	}
	var channels gitopsv1alpha1.NotificationChannelList
	if err := w.Client.List(ctx, &channels, client.InNamespace(w.Namespace)); err != nil {
		return err
	}
	var projects gitopsv1alpha1.ProjectList
	if err := w.Client.List(ctx, &projects, client.InNamespace(w.Namespace)); err != nil {
		return err
	}
	for _, e := range events {
		for i := range channels.Items {
			ch := &channels.Items[i]
			if wants(ch, projects.Items, e) {
				// How it went is written on the channel.
				_ = Deliver(ctx, w.Client, w.Sender, ch, e.event.Message(ch.Spec.Language, w.URL))
			}
		}
	}
	return nil
}

func wants(ch *gitopsv1alpha1.NotificationChannel, projects []gitopsv1alpha1.Project, e projectEvent) bool {
	if e.project == "" {
		return ch.Spec.ClusterAlerts
	}
	if !slices.Contains(ch.Spec.Projects, e.project) {
		return false
	}
	for _, p := range projects {
		if p.Name != e.project {
			continue
		}
		for _, n := range p.Spec.Notifications {
			if n.Channel == ch.Name {
				return slices.Contains(n.Events, e.subscription)
			}
		}
	}
	return false
}

// Deliver sends a message to a channel and writes on it how that went.
func Deliver(ctx context.Context, c client.Client, s *Sender, ch *gitopsv1alpha1.NotificationChannel, m Message) error {
	var secret corev1.Secret
	err := c.Get(ctx, types.NamespacedName{Namespace: ch.Namespace, Name: ch.Spec.SecretRef.Name}, &secret)
	if err == nil {
		err = s.Send(ctx, ch.Spec, string(secret.Data[SecretKey]), m)
	}
	before := ch.DeepCopy()
	if err != nil {
		ch.Status.LastError = short(err.Error())
		logf.FromContext(ctx).Info("Could not send a notification", "channel", ch.Name, "error", ch.Status.LastError)
	} else {
		now := metav1.Now()
		ch.Status.LastSentAt, ch.Status.LastError = &now, ""
	}
	if perr := c.Status().Patch(ctx, ch, client.MergeFrom(before)); perr != nil {
		logf.FromContext(ctx).Error(perr, "Could not record how a notification went", "channel", ch.Name)
	}
	return err
}

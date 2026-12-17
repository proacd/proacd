package v1alpha1

// The resources of a project (its Applications, Environments and Pipelines) live in a namespace of
// their own, so two projects can both have an environment called "dev". What the whole hub shares (the
// Projects, Repositories, Clusters, Users and Groups) lives in the namespace of the hub.
const (
	// ProjectNamespacePrefix starts the name of the namespace of every project.
	ProjectNamespacePrefix = "proj-"

	// MaxProjectNameLength keeps the name of the namespace of a project within the 63 characters Kubernetes allows.
	MaxProjectNameLength = 63 - len(ProjectNamespacePrefix)

	// LabelProject marks the namespace of a project with the name of the project.
	LabelProject = "gitops.proacd.io/project"
)

// ProjectNamespace is the namespace that holds the Applications, Environments and Pipelines of a project.
func ProjectNamespace(project string) string { return ProjectNamespacePrefix + project }

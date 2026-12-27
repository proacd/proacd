<p align="center">
  <img src="docs/assets/app-icon-rounded-1024.png" alt="ProaCD" width="128" height="128">
</p>

# ProaCD

GitOps with environment promotion built in.

ProaCD is a GitOps engine for Kubernetes: a hub (control plane) reads Git, renders manifests and decides what each cluster should run, while a lightweight agent in every cluster pulls and applies that state. The hub never stores cluster credentials.

> Status: 1.0. The Kubernetes API is still `v1alpha1` and can change between releases: read the release notes before you upgrade.

## Screenshots

![Pipelines grouped by project, stage by stage](website/src/assets/screens/en/pipelines.png)

![Approving a promotion, with the difference](website/src/assets/screens/en/approval.png)

![Drawing a pipeline as a route: a port for each environment and a barrier with its rule](website/src/assets/screens/en/pipeline-editor.png)

![Applications with the version each one runs](website/src/assets/screens/en/applications.png)

![The settings of an environment, as a form](website/src/assets/screens/en/settings.png)

## MVP scope

- Declarative sync from Git (plain YAML, Helm, Kustomize) with prune and self-heal
- Linear environment promotion (dev, stg, prod) with approvals and health gates, for the applications ProaCD manages (templates in your repository, values and versions in a configuration repository)
- Explain why an application is OutOfSync
- User, group and role management with OIDC and RBAC per project and environment
- Web UI, CLI (`proa`) and a gRPC/REST API
- Importer for ArgoCD `Application` resources

## Resource model

All resources live in the `gitops.proacd.io/v1alpha1` API group. Where they live in the cluster depends on who owns them:

- **The hub** shares `Project`, `Repository`, `Cluster`, `User` and `Group` across all projects, so they live in its own namespace, `proacd-system` (`--users-namespace` changes it).
- **A project** keeps its `Environment`, `Pipeline` and `Application` in a namespace of its own, `proj-<project name>`, which the hub creates with the project. That is why two projects can both have an environment called `dev`. The name of a project can have at most 58 characters, and a namespace of that name that ProaCD did not create is never taken over. An application or a pipeline outside the namespace of its project is refused, so whoever may create things in `proj-shop` is whoever the project `shop` trusts.

| Kind | Purpose |
| --- | --- |
| `Project` | Tenant boundary: allowed repositories, destinations and roles |
| `Repository` | A Git, OCI or Helm source and its credentials |
| `Cluster` | A target cluster and its agent registration |
| `Environment` | A named place to deploy (cluster and namespace) |
| `Pipeline` | Ordered stages of environments of a managed application, with approvals, gates and wait times |
| `Application` | What to deploy (source) and where (destination) |

Examples are in [`config/samples`](config/samples).

## Web UI

The hub serves the UI at the same address as the API (port 8082 by default) when it was built with it. Sign in uses your identity provider: register `https://<hub>/callback` as a redirect URI of a public OIDC client (authorization code with PKCE, no secret) whose ID is the one given to `--oidc-client-id`.

The UI lists applications (with why one is out of sync and a Sync button), shows pipelines stage by stage with an Approve button, and lists clusters and their agents. It is available in English, Portuguese (Brazil) and Spanish and follows the browser language.

```bash
make ui                                   # builds web/ into the hub binary
cd web && yarn install && yarn dev        # development server, proxies /api to http://localhost:8082
```

## Command line

`proa` signs in with the user name and password of a `User` of the hub, or through your identity provider, and keeps the session in your user config directory, readable only by you.

- **Password.** `proa login --server <url> --username <name>` asks for the password without showing it. It is the default when the hub has no identity provider. For scripts, pipe it with `--password-stdin` or set `PROA_PASSWORD`; the password itself is never saved, only the session token the hub answers with. That session lasts as long as the hub's `--session-ttl` (12 hours by default) and ends sooner if the password changes or the user is disabled; then run `proa login` again. After five wrong passwords the hub makes you wait a minute.
- **Identity provider.** `proa login --sso` (the default when the hub has one and you give no user name) opens the browser: authorization code with PKCE on a random local port, so the provider must allow loopback redirects such as `http://127.0.0.1:<port>/callback`. The token is refreshed on its own.

```bash
go build -o proa ./cmd/proa
proa login --server https://proacd.example.com
proa whoami
proa app list                       # -p shop for one project, -o json for scripts
proa app get web                    # includes why it is out of sync (-p shop if two projects have a web)
proa app sync web
proa pipeline get shop
proa pipeline approve shop prod     # shows the pending change and asks first
proa pipeline promote shop prod     # skips the wait of a stage that is scheduled (promoteAfter)
proa pipeline pause shop            # freezes every promotion until: proa pipeline resume shop
proa cluster list
```

`proa pipeline approve` approves one exact change: pass `--proposal <id>` to approve a change you already reviewed, or `-y` to skip the question.

## Importing from ArgoCD

`proa import argocd` converts ArgoCD manifests into ProaCD resources. It works on files, needs no login and touches no cluster. Export from the ArgoCD cluster, convert, review, then apply to the hub:

```bash
kubectl -n argocd get applications.argoproj.io,appprojects.argoproj.io -o yaml > argocd.yaml
kubectl -n argocd get secrets -l 'argocd.argoproj.io/secret-type in (repository,cluster)' -o yaml >> argocd.yaml

proa import argocd -f argocd.yaml -n default > proacd.yaml   # findings go to the standard error
kubectl apply -f proacd.yaml
```

| ArgoCD | ProaCD |
| --- | --- |
| `AppProject` | `Project`: repositories, destinations, cluster resources and roles (`get` becomes `view`, `sync` becomes `sync`, `*` becomes `admin`) |
| `Application` | `Application`: source (Git, Helm, Kustomize, directory), destination, `automated` prune and self-heal, `CreateNamespace=true` (`createNamespace`) and the resources finalizer (`deletionPolicy: Delete`) |
| repository `Secret` | `Repository` pointing at a Secret you create yourself |
| cluster `Secret` | `Cluster` that you connect with an agent |

Credentials are never copied: the output has no tokens, passwords or keys, and the report says which Secrets to create. Everything ProaCD cannot express is listed instead of being dropped silently: `ApplicationSet`, applications with several sources or with a chart from a Helm repository (skipped, as errors), SSH repository URLs (rewritten to HTTPS), Helm parameters and inline values, Kustomize options, `ignoreDifferences`, other sync options and retries, sync windows, per-application policies and deny policies. The command exits with an error if something was skipped, or on any finding with `--strict`.

Name a destination server with `--cluster https://10.0.0.5:6443=prod`. Environments and pipelines have no ArgoCD counterpart, so you create those by hand.

## Applications

An `Application` deploys one path of a `Repository` (plain YAML, Helm or Kustomize, detected from the files) to the cluster and namespace of an `Environment` (`spec.environment`, which the controller follows if the environment moves), or, for an application that belongs to no environment, to the `spec.destination` you write. Besides the source and where it goes:

```yaml
spec:
  syncPolicy:
    automated: {prune: true, selfHeal: true}   # without it, sync by hand: proa app sync
    createNamespace: true                      # create the destination namespace if it is missing
  deletionPolicy: Delete                       # Orphan (default) leaves the resources when the Application is deleted
```

Helm charts are rendered against the target cluster, so a chart's `kubeVersion` constraint and `.Capabilities.APIVersions` see that cluster. A namespace made by `createNamespace` is not part of the application and is never removed. With `deletionPolicy: Delete` the application is held until the resources it deployed are deleted, which needs its cluster to be reachable; if the cluster is gone for good, remove the finalizer `gitops.proacd.io/resources` by hand.

## Connecting a cluster

The hub never holds credentials for a workload cluster. An agent in that cluster dials the hub, so the cluster only needs outbound access. The hub then sends the Kubernetes API calls it needs over that connection, and the agent runs them with its own service account.

In the UI, hub administrators can do the three steps below from **Clusters → Add cluster**, which gives one command (Helm or `kubectl`) with the address and the token filled in. By hand:

1. In the hub, create a `Cluster`. The controller creates the Secret `<name>-agent-token` with a random token (or use `spec.agentTokenSecretRef` to bring your own).

   ```bash
   kubectl apply -f config/samples/gitops_v1alpha1_cluster.yaml
   kubectl get secret dev-agent-token -o jsonpath='{.data.token}' | base64 -d
   ```

2. In the workload cluster, create the token Secret and install the chart of the agent ([`charts/agent`](charts/agent)). An agent installed with `kubectl` before can be handed over to it with `--take-ownership`.

   ```bash
   kubectl create namespace proacd-agent
   kubectl -n proacd-agent create secret generic proacd-agent-token --from-literal=token=<token>
   helm upgrade --install proacd-agent oci://ghcr.io/proacd/charts/proacd-agent \
     --namespace proacd-agent \
     --set hubURL=https://agents.example.com/connect \
     --set clusterNamespace=proacd-system \
     --set cluster=dev \
     --set existingSecret=proacd-agent-token
   ```

3. `kubectl get cluster` shows `Connected` once the agent is up. Environments and applications can then use that cluster.

The hub serves agents on `--agent-bind-address` (default `:8090`, path `/connect`). The default install has a Service, `proacd-hub` in `proacd-system`, with ports `agent` (8090) and `api` (8082): expose it with an ingress or a load balancer, and use that address as `--hub-url` of the agent. Serve it over TLS, either with `--agent-cert-file` and `--agent-key-file` or behind a TLS-terminating ingress: the token travels in a header.

The agent only forwards ordinary resource and discovery calls. It refuses `exec`, `attach`, `portforward`, `proxy`, `log` and watch requests, and it never forwards identity headers.

The cluster named `in-cluster` is always the cluster the hub runs in and needs no agent.

## Promotion by merge request

Only applications managed by ProaCD are promoted: a stage is the `release.yaml` (image tag and commit of the templates) of the application in one environment of the configuration repository, and a promotion copies it to the next stage. Applications that apply manifests from a repository change when those manifests change.

With `strategy: PullRequest`, a promotion is pushed to the branch `proacd/<pipeline>/<stage>-<proposal>` and ProaCD opens a merge request (GitLab) or pull request (GitHub) from it, then follows it: it shows the address in `status.stages[].pullRequest`, never opens a second one for the same change, and reports one that was closed without merging. Merging it makes the target stage deploy the change.

The host is detected from the repository URL (`github.com`, or a host with `gitlab` in its name); set `spec.provider` on the `Repository` otherwise, and `spec.apiURL` when the API is not at the same address. The Secret of the repository needs a `token` (or `password`) that can push branches and open merge requests: for GitLab a project access token with the `api` scope, for GitHub a token with `repo` access.

## Users and permissions

ProaCD can sign people in in two ways, alone or together: an OIDC provider, which proves who a person is and which groups they belong to, or `User` resources of the hub itself (see below). Either way, each `Project` maps groups to roles:

```yaml
roles:
  - name: developer
    groups: [shop-devs]
    permissions: [view, sync, promote]
    environments: [shop-dev, shop-stg]   # names of Environment resources; empty means every environment
  - name: release-manager
    groups: [shop-release]
    permissions: [approve]
    environments: [shop-prod]
```

Permissions are `view`, `sync`, `promote`, `approve` and `admin`. `admin` includes the others, and any permission also lets the user view. Groups named in `--admin-groups` hold every permission in every project.

**Users with a password.** Without an identity provider, people sign in to the UI with a user name and a password that you manage with `kubectl`. The hub does this by default (`--local-users`, on):

```yaml
apiVersion: gitops.proacd.io/v1alpha1
kind: User
metadata:
  name: dana                  # the user name
spec:
  displayName: Dana Developer
  email: dana@example.com
  groups: [shop-devs]         # matched against the groups of the Project roles
  # passwordSecretRef: {name: dana-pw, key: password}   # bring your own; at least 8 characters
  # disabled: true
```

ProaCD creates the password for you, as a random 24 character string in the Secret `<name>-password`, next to the User in the hub's namespace. Read it with `kubectl -n proacd-system get secret dana-password -o jsonpath='{.data.password}' | base64 -d`. To choose it yourself, create a Secret and point `passwordSecretRef` at it. Changing the password, disabling the user or deleting it ends their sessions at once, and their groups are read from the `User` on every call, so a change of groups applies without signing in again.

A new installation has no users, so the hub creates one, **`admin`**, in the group `proacd-admins` (which holds every permission, like `--admin-groups`), with a generated password in the Secret `admin-password`; the hub's log tells you the command to read it. `proa admin password` shows it too, reading the cluster of your kubeconfig, without signing in. It is created only when no `User` exists at all, so deleting it later is final. Anyone who can read Secrets in the hub's namespace can read these passwords, as they could read any other credential there.

A session lasts 12 hours (`--session-ttl`) and is signed with a key the hub keeps in the Secret `proacd-session-key`. After five wrong passwords for a user name, that name waits a minute before it is tried again. Serve the hub over TLS: the password travels once, in the sign in request. `proa` signs in with OIDC only for now. Turn the feature off with `--local-users=false`.

Enable the REST API with an OIDC provider, with local users, or with both. For OIDC, give the hub the provider:

```
--oidc-issuer=https://idp.example.com
--oidc-client-id=proacd
--oidc-groups-claim=groups        # default
--admin-groups=platform-admins
--api-bind-address=:8082          # default
```

Callers send an ID token, or the session token of a user with a password, as `Authorization: Bearer <token>`. An ID token must be issued for the client ID, by the issuer, and unexpired. `POST /api/v1/login` with `{"username": "...", "password": "..."}` answers with a session token; it is the only call that needs no token besides `GET /api/v1/config`.

| Call | Needs |
| --- | --- |
| `GET /api/v1/me` | any valid token; lists the caller's permissions per project |
| `POST /api/v1/namespaces/{ns}/applications/{name}/sync` | `sync` on one of the environments the application deploys to |
| `POST /api/v1/namespaces/{ns}/pipelines/{name}/stages/{stage}/approve` with `{"proposal": "<id>"}` | `approve` on the stage's environment, and a group listed in the stage's `approval.groups` when it has any |

An approval names the exact proposal that was reviewed, so it stops being valid if the files change. The approver is written to the commit message (`Approved-by:`).

**History and rollback.** An application remembers its last 10 syncs (`status.history`): the commit, when, who asked and how (automatic, manual or rollback). The page of the application lists them, and `proa app history NAME` prints them. To go back to one, use "Roll back" on that row, or `proa app rollback NAME ID`. The hub syncs the commit of that sync again, as it was, with the same permission as a manual sync (`sync`). Git is not changed, so the application shows as OutOfSync ("Rolled back to …") until Git is fixed or someone syncs again. Automatic sync would put the newer revision back at once, so a rollback is refused while it is on: pause the application with the checkbox of the dialog or `--pause-auto-sync`, and resume it when Git is fixed. A self-healing sync of the same revision is not recorded, so repairs do not push older revisions out of the list. Applications the hub installs by itself cannot be rolled back, and neither does a rollback undo a pipeline promotion: to undo one, revert the change in Git.

**Pause.** `proa app pause NAME` (or "Pause sync" in the UI) stops an application from syncing by itself without changing its sync policy; a manual sync still works. `proa app resume NAME` brings it back. It takes the `sync` permission. `proa pipeline pause NAME` stops promotions instead.

**Secrets.** The page of clusters shows whether each cluster has the [External Secrets Operator](https://external-secrets.io), and who installed it. For a cluster that does not, an administrator of the hub can choose "Enable secrets": ProaCD installs the operator (chart 2.15.0, operator v2.15.0) in the namespace `external-secrets` and keeps it, with drift correction, as the application `external-secrets-<cluster>` of the project `proacd-addons`. The chart is packed into the hub, so nothing is downloaded and the cluster needs no access to a chart repository; the version changes only with a release of ProaCD. An operator somebody else installed is never taken over. "Stop managing" removes the application but leaves the operator running, because deleting it would delete its CRDs and with them every `ExternalSecret` and the Secrets they make. The operator can read and write Secrets in every namespace of the cluster.

An `ExternalSecret`, `ClusterExternalSecret`, `SecretStore`, `ClusterSecretStore` or `PushSecret` that an application manages shows its health in the resource tree: healthy when its Ready condition is True, degraded with the reason and message when it is False (a store that cannot sign in, a secret the provider denies), and progressing until the operator has looked at it. A failing secret therefore makes its application degraded, and holds a pipeline stage that requires health.

**Webhooks.** By default the hub looks at Git every 3 minutes. A webhook makes a push show up at once: in the repository form, choose "Create webhook", then add it on the Git host with the address and the secret shown (the secret is shown once; "Make a new secret" replaces it). On GitHub use the content type `application/json` and the push event; on GitLab paste the secret in "Secret token" and choose push events. The hub checks the signature (`X-Hub-Signature-256`) or the token (`X-Gitlab-Token`), and every application and pipeline that uses the repository looks at Git right away; other events and pings are answered and ignored. The address `/api/v1/webhooks/<namespace>/<repository>` needs no sign-in, so the hub must be reachable from the Git host. With `kubectl`, a Secret `<repository>-webhook` with the key `secret`, owned by the Repository, does the same. The 3 minutes stay as a safety net.

**Notifications.** Administrators of the hub add Slack, Telegram or email (Resend) channels under **Notifications** and choose which projects may use them; each project picks what it is told: versions waiting for approval, failures and deployments. A channel can also warn when a cluster agent disconnects. Set `externalURL` in the chart values when the links should use another address than the ingress.

**Private registries.** Administrators of the hub register each one once (**Registries**, or a `Registry` resource in the hub namespace) with its host, a Docker configuration Secret and the projects that may use it. Pipelines of those projects use it to look for new images, unless the image has a `secretRef` of its own.

**CI webhook.** Instead of watching the registry, a CI can announce each new image with a `POST` and a token of that application: the version goes into the first stage at once, and is promoted as usual. The UI shows what to add to GitHub Actions and GitLab CI.

**Release tags.** A stage that asks for approval can set `createTag` (`repository` and `image`): approving it tags the commit the image was built from, with the name given by whoever approves (by default that of the image tag being promoted), before anything is promoted.

**Opening pull requests.** With the `PullRequest` strategy the hub opens the pull request (GitHub) or merge request (GitLab) itself, which needs an access token of the Git host. By default it uses the token of the `Repository`. A repository that uses an SSH key has no such token, so a pipeline can keep its own: type it on the pipeline screen, under **Advanced**, or send `pullRequestToken` when creating or changing the pipeline through the API (`removePullRequestToken: true` drops it). The hub keeps it in a Secret named `<pipeline>-pull-request` in the namespace of the project, owned by the pipeline, and never sends it back; with `kubectl`, point `spec.pullRequest.secretRef` at a Secret of your own with the key `token`. The repository must have its `provider` set. The token needs permission to push branches and open pull requests in the repository, and the pipeline reports `PullRequestTokenNotFound` when its Secret is missing.

**Waiting before a promotion.** A stage can say `promoteAfter: 72h`: what was promoted into the previous stage must have been healthy there that long before it is promoted into this one (a "soak time"). The wait is of one exact change: it starts when the previous stage runs that change and is healthy, and it starts again if the change is replaced or the previous stage stops being healthy. When it ends the promotion goes on as usual, so an approval, when the stage requires one, is still asked for. The stage shows `Scheduled` and when it is due. People with the `promote` permission can skip the wait (`POST …/pipelines/{name}/stages/{stage}/promote` with `{"proposal": "<id>"}`, or `proa pipeline promote NAME STAGE`) and can freeze a whole pipeline (`POST …/pipelines/{name}/pause` with `{"paused": true}`, or `proa pipeline pause NAME`, `resume`): while it is paused nothing is promoted, and applications keep syncing. Freezing takes `promote` for the whole project, not only for some environments.

Besides these, the API has read calls for the UI and the CLI: `GET /api/v1/applications`, `/pipelines`, `/clusters` and `/projects`, and one resource each at `/api/v1/namespaces/{ns}/applications/{name}` and `/pipelines/{name}`. `GET /api/v1/namespaces/{ns}/applications/{name}/tree` reads the application's objects live from its cluster and returns them as a tree (Deployment → ReplicaSet → Pod, Job → Pod, and so on) with health and a short status line for each; it answers 502 when the cluster cannot be reached.

An administrator of a project (or of the hub) manages its applications: `POST /api/v1/namespaces/{ns}/applications` with `{"name": …, "spec": …}` creates one, `PUT …/applications/{name}` with `{"spec": …, "resourceVersion": …}` changes one, and `DELETE` removes it (what happens to the objects it deployed follows its `deletionPolicy`). The repository must exist and be allowed by the project, and so must the cluster and the namespace. Give an `environment` of the project in the spec and its cluster and namespace are used (the `destination` sent is ignored); without one, give the `destination`. An application cannot move to another project. The interface creates projects and repositories in the namespace of the hub (`proacd-system` by default, the one the hub runs in or `--users-namespace`), which `GET /api/v1/me` returns as `hubNamespace`; what a project holds (applications, environments and pipelines) lives in the namespace `proj-<project>`, and the path of those calls takes that namespace; `GET /api/v1/me` returns the prefix as `projectNamespacePrefix`. Nothing is created in `default`. Environments and pipelines are managed by administrators of their project (or of the hub): `POST /api/v1/namespaces/{ns}/environments` with `{"name": …, "spec": {"project": …, "cluster": …, "namespace": …}}`, and `POST /api/v1/namespaces/{ns}/pipelines` with `{"name": …, "spec": {"project": …, "repository": …, "branch": …, "strategy": "Commit" | "PullRequest", "stages": [{"name": …, "environment": …, "path": …, "approval": {"required": true, "groups": […]}}]}}`; both have `PUT …/{name}` and `DELETE …/{name}`. The hub checks what a form cannot: the repository and the cluster exist and the project allows them, the repository is the configuration repository, each stage is the `release.yaml` of the same application in one environment, stages, paths and environments are not repeated, every stage's environment belongs to the project, and an environment that a pipeline still uses cannot be deleted. The project of an environment or pipeline cannot change. `GET /api/v1/repositories` lists the repositories (address, host, whether they are reachable, how many applications use them, never the credentials) to administrators of the hub and of projects. Only administrators of the hub change them: `POST /api/v1/namespaces/{ns}/repositories` with `{"name": …, "spec": {"url": …}, "credentials": {"username": …, "token": …}}` creates one (the credentials go into a Secret the hub keeps, owned by the repository), `PUT …/repositories/{name}` changes it (credentials left out stay as they are; `removeCredentials` clears them), and `DELETE` removes it unless an application still uses it. Only `https://`, `http://`, `ssh://` and `git@host:path` addresses are accepted. Over HTTPS the credentials are an access token (or a user name and password). Over SSH they are a private key (`sshPrivateKey`, with `passphrase` when it is protected) and, optionally, the host keys of the server (`knownHosts`). ProaCD always checks the server and never trusts the first key it sees, nor falls back to an SSH agent. It trusts, in this order: the `knownHosts` of the repository when set (and nothing else); otherwise the lines of the `known_hosts` key of the ConfigMap `proacd-ssh-known-hosts` in the hub namespace, which administrators fill once for servers of their own (for example from `ssh-keyscan -t ed25519 host`, checked against the fingerprints the host publishes), plus the host keys of GitHub, GitLab.com and Bitbucket Cloud that ship with ProaCD. A repository on a server that none of them vouches for is refused with a message that says how to fix it. In a Secret you keep yourself, the keys are `ssh-privatekey`, `known_hosts` (optional) and, if needed, `passphrase`. Reading the repository and the `Commit` promotion strategy work with the key alone; the `PullRequest` strategy also needs an access token for the GitHub or GitLab API, which a key does not give. The cluster the hub runs in, `in-cluster`, is always listed by `GET /api/v1/clusters`. They only return what the caller may view; an application or pipeline the caller may not see answers 404. `GET /api/v1/users` lists the users with a password, to administrators only (never their passwords). `GET /api/v1/config` is public and only tells clients which identity provider to use, and whether passwords are accepted.

Administrators of the hub (and, for their own project, its administrators) also manage access through the API, and the UI uses the same calls:

- `POST /api/v1/users` creates a user (`name`, and optionally `displayName`, `email`, `groups`, `disabled`, `password`). Without a password the hub generates one and returns it once, in the answer. `PUT /api/v1/users/{name}` changes the display name, email, groups and `disabled`; `DELETE /api/v1/users/{name}` removes the user. `POST /api/v1/users/{name}/password` sets a new password (or generates one). The hub refuses to disable, delete or take the administrator groups from the user making the call, so nobody locks themselves out. Changing a password, disabling or deleting a user ends their sessions.
- `POST /api/v1/namespaces/{ns}/projects` creates a project (`name`, `spec`); `DELETE` removes one, and is refused with 409 while applications, environments or pipelines still use it. `PUT /api/v1/namespaces/{ns}/projects/{name}` changes one. An administrator of the project may change its description, look and roles; repositories, destinations and cluster resources are for administrators of the hub only. Roles need a unique name, at least one group and at least one permission (`view`, `sync`, `promote`, `approve`, `admin`).
- `GET /api/v1/groups` lists the groups with their members and what they may do in each project. A group has no resource of its own: it exists while a user is in it or a project role names it. `PUT /api/v1/groups/{name}` (hub administrators) sets the members and the access of a group, creating it if it is new; the access is kept in one role per project, named like the group, and roles shared with other groups are not touched. `DELETE /api/v1/groups/{name}` takes the group from every user and role, and removes the roles nobody holds anymore. Groups that give administrator access to the hub are not deleted here.
- `GET /api/v1/environments` lists the environments of the projects the caller may view, which the roles editor offers for scoping a role.

`GET /api/v1/projects` lists the projects the caller can view. The `roles` of a project, which name groups, are returned only to its administrators; the UI shows them under Users.

**Project icon.** A project can set how it looks in the UI. Nothing is uploaded: use a short text (an emoji) or the address of an image.

```yaml
spec:
  display:
    icon: "🛍️"                              # up to 16 characters
    iconURL: https://example.com/shop.png    # https only; replaces the icon when it loads
    color: "#f26b3a"                         # #rrggbb
```

The browser of each user loads `iconURL` from its host, so that host sees who opens the UI (the request carries no referrer). Prefer an image hosted by your own organization. A project without a display shows its initial on a color picked from its name.

Serve the API over TLS (an ingress is enough): the token travels in a header.

**Approvals cannot be forged with `kubectl`.** The default install includes an admission policy ([`config/policy`](config/policy/approval_policy.yaml), a `ValidatingAdmissionPolicy`, Kubernetes 1.30+, no webhook server or certificates) that rejects any request that adds or changes the `approve.gitops.proacd.io/*`, `approver.gitops.proacd.io/*` and `promote.gitops.proacd.io/*` annotations of a `Pipeline` unless it comes from the hub's own service account. Because the API runs inside the hub, approvals made through it, and only those, go through, after the group check above. Cluster administrators are rejected too; removing an approval is allowed, so anyone who can edit a Pipeline can revoke one. The policy names the service account `proacd-system/proacd-controller-manager`: if you install the hub under another namespace or prefix, edit it. To break the glass, delete the `ValidatingAdmissionPolicyBinding`.

A second policy, [`config/policy/sync_policy.yaml`](config/policy/sync_policy.yaml), does the same for the annotation that requests a manual sync of an `Application` (`gitops.proacd.io/sync`): only the API, after checking the `sync` permission, can set it. Use `proa app sync` or the UI. Roles are still checked only by the API, so keep Kubernetes RBAC on the hub cluster limited to administrators: someone who can edit an Application's spec can change what it deploys.

## Development

Requirements: Go 1.27, Docker, kubectl and [kind](https://kind.sigs.k8s.io/).

```bash
make manifests generate   # regenerate CRDs and deepcopy code
make test                 # unit and envtest suite
make run                  # run the controller against your current kubeconfig
```

The repository is scaffolded with [Kubebuilder](https://book.kubebuilder.io/). See [CONTRIBUTING.md](CONTRIBUTING.md) for the checks that CI runs and how releases are made: pushing a `vX.Y.Z` tag publishes the container images (GitHub Container Registry and Docker Hub), the `proa` CLI (archives and Homebrew), the Helm chart and the install manifest.

## Documentation

- [Installing ProaCD](docs/install.md): requirements, install, first sign-in, exposing the hub, configuration, upgrade and uninstall.
- The documentation site, in [`website/`](website): guides for every feature, each with the UI way and the manifests way, plus the CLI, API and resource reference. Run it with `cd website && yarn install && yarn dev`; `yarn build` writes plain static files to `website/dist`. It is published to GitHub Pages by `.github/workflows/docs.yml`.

Documentation is written in English, with translations to Brazilian Portuguese and Spanish (the site has all three). The UI is internationalized; the CLI is English only.

## License

Apache License 2.0. See [LICENSE](LICENSE).

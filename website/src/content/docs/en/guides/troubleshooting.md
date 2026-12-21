---
title: Troubleshooting
description: What to check when something does not work.
sidebar:
  order: 10
---

| What you see | What to check |
| --- | --- |
| The Deployment never becomes ready | `kubectl -n proacd-system logs deploy/proacd-controller-manager`, and that the image can be pulled. |
| `admin-password` does not exist | The hub creates it only when there is no `User` yet: list them with `kubectl -n proacd-system get users`. |
| Sign-in says the password is wrong | Read it again from the Secret. After five wrong tries the hub makes you wait a minute. |
| A cluster stays `Disconnected` | The agent log, and that its hub address reaches port 8090 of the hub through your ingress, over TLS, with websockets allowed. |
| An application is `Unknown` | Its conditions say why: `RepositoryNotFound`, `FetchFailed`, `ClusterUnavailable`. Run `proa app get NAME`. |
| `ProjectDenied` | The project does not allow the repository, the cluster or the namespace. Add it to the project. |
| "Secret does not exist" when saving a repository | The Secret may take a moment to be created; the hub retries a few times before it says so. |
| An approval or sync by hand is rejected | That is the admission policy at work. Use the UI, `proa pipeline approve` or `proa app sync`. |
| A pull request is not opened | The repository needs `provider` set and a token that can push branches and open pull requests, in the repository or in the pipeline (`PullRequestTokenNotFound`). |
| A push does not show up at once | Without a webhook the hub looks every 3 minutes. See [Repositories](/en/guides/repositories/). |
| Enabling secrets answers a conflict | An operator installed by someone else is never taken over, or the cluster cannot be reached. |
| `spec.source.repository: Required value` | The CRDs of the cluster are older than the hub. Apply the CRDs of the new version again. |

---
title: Importing from Argo CD
description: Convert your Argo CD resources to ProaCD.
sidebar:
  order: 9
---

`proa import argocd` converts Argo CD manifests into ProaCD resources. It works on **files**, needs no sign-in and touches no cluster. Export from the Argo CD cluster, convert, review, then apply to the hub:

```bash
kubectl -n argocd get applications.argoproj.io,appprojects.argoproj.io -o yaml > argocd.yaml
kubectl -n argocd get secrets -l 'argocd.argoproj.io/secret-type in (repository,cluster)' -o yaml >> argocd.yaml

proa import argocd -f argocd.yaml --hub-namespace proacd-system > proacd.yaml   # findings go to the standard error
kubectl apply -f proacd.yaml
```

## What becomes what

| Argo CD | ProaCD |
| --- | --- |
| `AppProject` | `Project`: repositories, destinations, cluster resources and roles (`get` becomes `view`, `sync` stays `sync`, `*` becomes `admin`) |
| `Application` | `Application`, in the namespace of its project: source (Git, Helm, Kustomize, directory), destination, automated prune and self-heal, `CreateNamespace=true` and the resources finalizer (`deletionPolicy: Delete`) |
| repository `Secret` | `Repository` pointing at a Secret **you create yourself** |
| cluster `Secret` | `Cluster` that you connect with an agent |

Credentials are **never copied**: the output has no tokens, passwords or keys, and the report says which Secrets to create.

## What is not converted

Everything ProaCD cannot express is listed instead of being dropped silently: `ApplicationSet`; applications with several sources or with a chart from a Helm repository (skipped, as errors); SSH repository URLs (rewritten to HTTPS); Helm parameters and inline values; Kustomize options; `ignoreDifferences`; other sync options and retries; sync windows; per-application policies and deny policies. The command exits with an error if something was skipped, or on any finding with `--strict`.

Name a destination server with `--cluster https://10.0.0.5:6443=prod`. Environments and pipelines have no Argo CD counterpart, so you create those by hand: see [Environments](/en/guides/environments/) and [Pipelines](/en/guides/pipelines/).

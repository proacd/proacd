---
title: What is ProaCD
description: The ideas you need before you start.
sidebar:
  order: 1
---

ProaCD is a GitOps engine for Kubernetes. You keep what you want to run in Git. ProaCD reads it, renders it (plain YAML, Helm or Kustomize), compares it with the cluster, and applies the difference. What sets it apart is that **promoting a change from one environment to the next is part of the product** for the applications it manages, with approvals and health checks, not something you assemble from scripts.

> ProaCD is a young project. The API is `v1alpha1` and can still change between releases.

## The parts

- **The hub** is the control plane. It runs in one cluster, as a single Deployment with the controllers, the REST API and the web UI.
- **Agents** run in every other cluster you deploy to. An agent dials the hub, so a workload cluster needs outbound access only. The hub sends the Kubernetes API calls it needs over that connection and the agent runs them with its own service account. **The hub never stores credentials of your clusters.**
- **The `proa` command line** talks to the hub API. The web UI talks to the same API.

The cluster that runs the hub is always available as `in-cluster` and needs no agent.

## The resources

Everything ProaCD knows is a Kubernetes resource of the group `gitops.proacd.io/v1alpha1`. You can create them in the UI or apply them as manifests: the result is the same.

| Resource | What it is |
| --- | --- |
| `Project` | A tenant. It lists which repositories its applications may deploy from, which clusters and namespaces they may deploy to, and which group may do what. |
| `Repository` | A Git repository and its credentials. Shared by all projects. |
| `Cluster` | A cluster you can deploy to, and the token its agent uses to connect. Shared by all projects. |
| `Environment` | A named place to deploy inside a project: a cluster and a namespace. For example `dev`, `stg`, `prod`. |
| `Application` | What to deploy (a path of a repository) and where (an environment, or a cluster and namespace). |
| `Pipeline` | The ordered stages of environments a change goes through, with approvals, health gates and wait times. |
| `User` | A person who signs in with a user name and a password. |

### Where they live

The hub keeps what all projects share (`Project`, `Repository`, `Cluster`, `User`) in its own namespace, `proacd-system`. Each project keeps its `Environment`, `Pipeline` and `Application` in a namespace of its own, `proj-<project name>`, which the hub creates with the project. That is why two projects can both have an environment called `dev`.

## How a change travels

1. A new image is published, or the templates of the application change. ProaCD writes that version in the `release.yaml` of `dev`, in the configuration repository.
2. The `dev` application syncs it. When it is healthy, the pipeline proposes the same version for `stg`.
3. If the stage needs approval, someone in the right group approves **that exact change**. If the stage has a wait time, it waits.
4. The pipeline writes the version to the `release.yaml` of `stg`, either as a commit or as a pull request, and the `stg` application syncs it. The same repeats for `prod`.

This is how [applications managed by ProaCD](/en/guides/managed-repository/) travel. An application that applies manifests from a repository changes when you change those manifests.

## Permissions

A role of a project gives groups permissions: `view`, `sync`, `promote`, `approve` and `admin`, optionally limited to some environments. A person belongs to groups, so a developer can sync and promote in `dev` and `stg` while only the release managers approve `prod`.

## UI, CLI or manifests

Each guide in this documentation shows two ways: **UI** and **Manifests**. Pick one at the top of any guide and the choice follows you through the pages. The `proa` command is described in the [CLI reference](/en/reference/cli/).

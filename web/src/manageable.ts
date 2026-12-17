import type { Me, Project } from './types'

/** Projects are told apart by their name: the name is unique in the hub. */
export const projectKey = (p: { metadata: { name: string } }) => p.metadata.name

/** The namespace that holds the environments, pipelines and applications of a project. */
export const projectNamespace = (me: Me | undefined, project: string) => `${me?.projectNamespacePrefix ?? 'proj-'}${project}`

/** The projects the person administers: the ones where they may create environments, pipelines and applications. */
export function manageableProjects(projects: Project[] | undefined, me: Me | undefined): Project[] {
  return (projects ?? []).filter((p) =>
    me?.admin || me?.projects.some((m) => m.name === p.metadata.name && m.permissions.includes('admin')))
}

/** Adds the current value to the choices, so that opening a form never changes it by itself. */
export const withCurrent = (options: string[], current: string | undefined) => (current && !options.includes(current) ? [current, ...options] : options)

export const allows = (allowed: string[] | undefined, value: string) => (allowed ?? []).includes('*') || (allowed ?? []).includes(value)

import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { allows } from '../manageable'
import type { Project } from '../types'
import { useToast } from './Toast'

/** Lets a project use a repository that was just created for it, so that it can be chosen right away. */
export function useAllowRepository() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const { mutate } = useMutation({
    mutationFn: ({ project, repository }: { project: Project; repository: string }) => api.updateProject(
      project.metadata.namespace, project.metadata.name,
      { ...project.spec, sourceRepositories: [...(project.spec.sourceRepositories ?? []), repository] },
      project.metadata.resourceVersion,
    ),
    onSuccess: (saved, { repository }) => {
      qc.setQueryData<Project[]>(['projects'], (old) => old?.map((p) => (p.metadata.name === saved.metadata.name ? saved : p)))
      void qc.invalidateQueries({ queryKey: ['projects'] })
      toast(t('repos.allowed', { name: repository, project: saved.metadata.name }))
    },
    onError: (error) => toast(error instanceof Error ? error.message : String(error), 'bad'),
  })
  return (project: Project | undefined, repository: string) => {
    if (project && !allows(project.spec.sourceRepositories, repository)) mutate({ project, repository })
  }
}

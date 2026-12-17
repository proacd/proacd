import { useOutletContext } from 'react-router-dom'
import { Environments } from './Environments'
import { Pipelines } from './Pipelines'
import type { ProjectContext } from './ProjectDetail'

// The sections of a project are the pages of the fleet, narrowed to that project.
const refOf = (c: ProjectContext) => ({ namespace: c.project.metadata.namespace, name: c.project.metadata.name })

export const ProjectEnvironments = () => <Environments project={refOf(useOutletContext<ProjectContext>())} />
export const ProjectPipelines = () => <Pipelines project={refOf(useOutletContext<ProjectContext>())} />

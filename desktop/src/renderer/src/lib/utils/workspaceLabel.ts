import type { Workspace } from "$lib/types/index.js"
import { workspaceLabel } from "$shared/workspace-label.js"
import { foldLabel, sshHost } from "$shared/workspace-presentation.js"

export { workspaceLabel }

export function canonicalSshHost(workspace: Workspace): string {
  return (
    workspace.canonicalSSHHost ||
    sshHost(workspace.id, workspace.context ?? "default")
  )
}

export function preferredSshHost(workspace: Workspace): string {
  if (workspace.preferredSSHHost) return workspace.preferredSSHHost
  if (workspace.pro || !workspace.sshHostAlias) {
    return canonicalSshHost(workspace)
  }
  return sshHost(workspace.sshHostAlias, workspace.context ?? "default")
}

export function workspaceMatchesQuery(
  workspace: Workspace,
  query: string,
): boolean {
  const needle = query.trim().toLowerCase()
  if (needle === "") return true
  const candidates = [
    workspaceLabel(workspace),
    workspace.id,
    preferredSshHost(workspace),
    canonicalSshHost(workspace),
    workspace.sshHostAlias,
  ]
  return candidates.some(
    (candidate) => !!candidate && candidate.toLowerCase().includes(needle),
  )
}

export function findLabelConflict(
  label: string,
  workspaces: Workspace[],
  ownId: string,
  context = "default",
): Workspace | undefined {
  const needle = foldLabel(label)
  if (needle === "") return undefined
  return workspaces.find(
    (workspace) =>
      (workspace.context ?? "default") === context &&
      workspace.id !== ownId &&
      foldLabel(workspaceLabel(workspace)) === needle,
  )
}

export function findAliasConflict(
  alias: string,
  workspaces: Workspace[],
  ownId: string,
  context = "default",
): Workspace | undefined {
  const trimmed = alias.trim().toLowerCase()
  if (trimmed === "") return undefined
  const host = sshHost(trimmed, context)
  return workspaces.find(
    (workspace) =>
      (workspace.context ?? "default") === context &&
      workspace.id !== ownId &&
      [canonicalSshHost(workspace), preferredSshHost(workspace)].some(
        (candidate) => candidate.toLowerCase() === host,
      ),
  )
}

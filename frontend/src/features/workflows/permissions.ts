import type { Role } from '../workspaces/useWorkspace';

// Solo deciden qué botones mostrar; los permisos los aplica el API (spec §7).

export function canEditWorkflows(role: Role): boolean {
  return role === 'owner' || role === 'editor';
}

export function canArchiveWorkflows(role: Role): boolean {
  return role === 'owner';
}

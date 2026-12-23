import { useOutletContext } from 'react-router';
import type { components } from '../../api/schema.gen';

export type Role = components['schemas']['Role'];

export interface Workspace {
  id: string;
  name: string;
  role: Role;
}

/** The workspace in the URL. Only for routes rendered inside AppLayout. */
export function useWorkspace(): Workspace {
  return useOutletContext<Workspace>();
}

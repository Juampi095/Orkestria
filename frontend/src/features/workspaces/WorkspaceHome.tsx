import type { components } from '../../api/schema.gen';

interface WorkspaceHomeProps {
  workspace: { name: string; role: components['schemas']['Role'] };
}

// Provisorio: la lista de workflows ocupa este lugar en la próxima unidad del Milestone 3.
export function WorkspaceHome({ workspace }: WorkspaceHomeProps) {
  return (
    <>
      <title>{`${workspace.name} · Orkestria`}</title>
      <h1>{workspace.name}</h1>
      <p>Your role: {workspace.role}</p>
    </>
  );
}

-- Índice para listar workflows paginados por keyset (spec §8, decisión D4 de
-- M1.5): orden (updated_at DESC, id DESC) dentro de un workspace. El id
-- desempata workflows editados en el mismo instante, así el orden es total y
-- ninguna fila se repite ni se pierde entre páginas. Reemplaza al índice sobre
-- workspace_id solo, que queda cubierto por el prefijo de este.

-- +goose Up
CREATE INDEX workflows_workspace_recent_idx ON workflows (workspace_id, updated_at DESC, id DESC);
DROP INDEX workflows_workspace_id_idx;

-- +goose Down
CREATE INDEX workflows_workspace_id_idx ON workflows (workspace_id);
DROP INDEX workflows_workspace_recent_idx;

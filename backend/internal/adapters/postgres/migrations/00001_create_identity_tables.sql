-- Identidad y tenancy (spec §6.1). Sin login todavía (ADR-011): las tablas
-- existen porque los workflows referencian workspace y autor.

-- +goose Up
CREATE TABLE users (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email         text NOT NULL,
    password_hash text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    disabled_at   timestamptz,
    CONSTRAINT users_email_key UNIQUE (email),
    -- El email se guarda normalizado: así la unicidad no depende de mayúsculas ni espacios.
    CONSTRAINT users_email_normalized CHECK (email <> '' AND email = lower(btrim(email)))
);

CREATE TABLE workspaces (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text NOT NULL CHECK (btrim(name) <> ''),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE workspace_members (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE RESTRICT,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    role         text NOT NULL CHECK (role IN ('owner', 'editor', 'viewer')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id)
);

-- La PK cubre las búsquedas por workspace; este índice cubre "workspaces de un usuario".
CREATE INDEX workspace_members_user_id_idx ON workspace_members (user_id);

-- +goose Down
DROP TABLE workspace_members;
DROP TABLE workspaces;
DROP TABLE users;

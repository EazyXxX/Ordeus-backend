-- +goose Up
CREATE TABLE kanban_projects (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title text NOT NULL,
    UNIQUE (user_id, id)
);

ALTER TABLE kanban_columns ADD COLUMN project_id uuid;
ALTER TABLE kanban_columns ADD FOREIGN KEY (user_id, project_id)
    REFERENCES kanban_projects(user_id, id) ON DELETE CASCADE;
ALTER TABLE kanban_columns ADD CHECK (project_id IS NULL OR user_id IS NOT NULL);
CREATE INDEX kanban_columns_board_idx ON kanban_columns(user_id, project_id, position, id);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kanban_done_column(account uuid) RETURNS uuid AS $$
    SELECT COALESCE(
        (SELECT done_column_id FROM users WHERE id = account),
        (SELECT id FROM kanban_columns WHERE user_id = account AND project_id IS NULL
         ORDER BY position DESC, id DESC LIMIT 1)
    )
$$ LANGUAGE sql STABLE;
-- +goose StatementEnd

-- +goose Down
-- Keep cards and columns by returning project columns to the main board.
DROP INDEX kanban_columns_board_idx;
ALTER TABLE kanban_columns DROP COLUMN project_id;
DROP TABLE kanban_projects;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kanban_done_column(account uuid) RETURNS uuid AS $$
    SELECT COALESCE(
        (SELECT done_column_id FROM users WHERE id = account),
        (SELECT id FROM kanban_columns WHERE user_id = account ORDER BY position DESC, id DESC LIMIT 1)
    )
$$ LANGUAGE sql STABLE;
-- +goose StatementEnd

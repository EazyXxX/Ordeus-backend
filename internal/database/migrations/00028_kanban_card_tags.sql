-- +goose Up
ALTER TABLE kanban_cards ADD COLUMN tags text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE kanban_cards DROP COLUMN tags;

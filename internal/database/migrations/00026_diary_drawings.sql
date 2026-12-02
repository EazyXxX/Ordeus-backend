-- +goose Up
-- Excalidraw schemes. The scene is the editor's own JSON, so it opens again as
-- it was; the preview is an SVG made in the browser, for lists and the book.
-- Like images, a drawing belongs to a zen capture until it becomes a note.
CREATE TABLE diary_drawings (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    note_id    uuid REFERENCES diary_notes (id) ON DELETE CASCADE,
    capture_id uuid REFERENCES diary_captures (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    scene      jsonb NOT NULL,
    preview    text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (num_nonnulls(note_id, capture_id) = 1)
);

CREATE INDEX diary_drawings_note_idx ON diary_drawings (note_id, id) WHERE note_id IS NOT NULL;
CREATE INDEX diary_drawings_capture_idx ON diary_drawings (capture_id) WHERE capture_id IS NOT NULL;

CREATE TRIGGER diary_drawings_set_updated_at BEFORE UPDATE ON diary_drawings
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- +goose Down
DROP TABLE diary_drawings;

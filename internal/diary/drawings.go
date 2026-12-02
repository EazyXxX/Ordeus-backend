package diary

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ordeus/backend/internal/auth"
	"ordeus/backend/internal/httpjson"
)

const (
	maxNoteDrawings = 5
	// A scene can carry pictures pasted into it, so it gets room for a few.
	maxSceneBytes   = 5 << 20
	maxPreviewBytes = 2 << 20
	// What the model reads of one scheme. A local model has little room.
	maxDrawingTextRunes = 1500
)

var errTooManyDrawings = errors.New("a note holds at most 5 drawings")

// DrawingRef is what a note lists; the version keeps a stale preview out of
// the browser's cache.
type DrawingRef struct {
	ID        string    `json:"id"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// drawingInput is a scene from the editor and the SVG it made of it.
type drawingInput struct {
	Scene   json.RawMessage `json:"scene"`
	Preview string          `json:"preview"`
}

func (input drawingInput) problem() string {
	switch {
	case len(input.Scene) == 0 || len(input.Scene) > maxSceneBytes:
		return "a scene must be at most 5 MB"
	case !json.Valid(input.Scene):
		return "scene is not JSON"
	case !strings.HasPrefix(strings.TrimSpace(input.Preview), "<svg") || len(input.Preview) > maxPreviewBytes:
		return "preview must be an SVG of at most 2 MB"
	}
	var scene excalidrawScene
	if err := json.Unmarshal(input.Scene, &scene); err != nil || scene.Type != "excalidraw" {
		return "not an Excalidraw scene"
	}
	return ""
}

// readDrawing binds a request body with a much higher limit than other JSON.
func readDrawing(w http.ResponseWriter, r *http.Request) (drawingInput, bool) {
	var input drawingInput
	r.Body = http.MaxBytesReader(w, r.Body, maxSceneBytes+maxPreviewBytes+1<<10)
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpjson.Error(w, http.StatusBadRequest, "invalid drawing")
		return input, false
	}
	if problem := input.problem(); problem != "" {
		httpjson.Error(w, http.StatusBadRequest, problem)
		return input, false
	}
	return input, true
}

func (s *Service) createDrawing(w http.ResponseWriter, r *http.Request) {
	noteID, ok := httpjson.PathID(w, r)
	if !ok {
		return
	}
	input, ok := readDrawing(w, r)
	if !ok {
		return
	}
	id, err := s.store.addDrawing(r.Context(), auth.UserID(r.Context()), noteID, input)
	switch {
	case errors.Is(err, errTooManyDrawings):
		httpjson.Error(w, http.StatusConflict, err.Error())
	case err != nil:
		fail(w, r, err)
	default:
		httpjson.Write(w, http.StatusCreated, map[string]string{"id": id})
	}
}

func (s *Service) updateDrawing(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.PathID(w, r)
	if !ok {
		return
	}
	input, ok := readDrawing(w, r)
	if !ok {
		return
	}
	tag, err := s.store.pool.Exec(r.Context(), `
		UPDATE diary_drawings SET scene = $3, preview = $4 WHERE id = $1 AND user_id = $2`,
		id, auth.UserID(r.Context()), []byte(input.Scene), input.Preview)
	finish(w, r, requireRow(tag.RowsAffected(), err))
}

func (s *Service) deleteDrawing(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpjson.PathID(w, r); ok {
		tag, err := s.store.pool.Exec(r.Context(),
			`DELETE FROM diary_drawings WHERE id = $1 AND user_id = $2`, id, auth.UserID(r.Context()))
		finish(w, r, requireRow(tag.RowsAffected(), err))
	}
}

func (s *Service) getDrawing(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.PathID(w, r)
	if !ok {
		return
	}
	var scene []byte
	err := s.store.pool.QueryRow(r.Context(),
		`SELECT scene FROM diary_drawings WHERE id = $1 AND user_id = $2`, id, auth.UserID(r.Context())).Scan(&scene)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNotFound
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]json.RawMessage{"scene": scene})
}

// drawingPreview serves the SVG for an <img>, where its scripts never run. The
// policy and the type header keep it inert when opened on its own too.
func (s *Service) drawingPreview(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.PathID(w, r)
	if !ok {
		return
	}
	var preview string
	err := s.store.pool.QueryRow(r.Context(),
		`SELECT preview FROM diary_drawings WHERE id = $1 AND user_id = $2`, id, auth.UserID(r.Context())).Scan(&preview)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNotFound
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:")
	// The page asks with ?v= set to the drawing's version, so a cached copy is never stale.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	_, _ = w.Write([]byte(preview))
}

// addDrawing checks the limit under a lock on the note, like addImage.
func (s *store) addDrawing(ctx context.Context, userID, noteID string, input drawingInput) (string, error) {
	id := uuid.Must(uuid.NewV7()).String()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var count int
		err := tx.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM diary_drawings WHERE note_id = n.id)
			FROM diary_notes n WHERE n.id = $1 AND n.user_id = $2 FOR UPDATE`, noteID, userID).Scan(&count)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if count >= maxNoteDrawings {
			return errTooManyDrawings
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO diary_drawings (id, note_id, user_id, scene, preview) VALUES ($1, $2, $3, $4, $5)`,
			id, noteID, userID, []byte(input.Scene), input.Preview)
		return err
	})
	return id, err
}

func (s *store) captureDrawings(ctx context.Context, captureID string) ([]json.RawMessage, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT scene FROM diary_drawings WHERE capture_id = $1 ORDER BY id`, captureID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (json.RawMessage, error) {
		var scene []byte
		err := row.Scan(&scene)
		return scene, err
	})
}

// excalidrawScene holds the parts of Excalidraw's format that say what a
// scheme means: shapes, their labels and the arrows between them.
type excalidrawScene struct {
	Type     string              `json:"type"`
	Elements []excalidrawElement `json:"elements"`
}

type excalidrawElement struct {
	ID           string             `json:"id"`
	Type         string             `json:"type"`
	Text         string             `json:"text"`
	Name         string             `json:"name"`
	ContainerID  string             `json:"containerId"`
	IsDeleted    bool               `json:"isDeleted"`
	StartBinding *excalidrawBinding `json:"startBinding"`
	EndBinding   *excalidrawBinding `json:"endBinding"`
	X            float64            `json:"x"`
	Y            float64            `json:"y"`
}

type excalidrawBinding struct {
	ElementID string `json:"elementId"`
}

var shapeTypes = map[string]bool{"rectangle": true, "ellipse": true, "diamond": true, "frame": true, "magicframe": true}

// describeDrawing turns a scene into lines a text model can read: the labelled
// shapes, the arrows between them and the loose text. Shapes are listed top to
// bottom, left to right, the way a scheme is usually read.
func describeDrawing(raw json.RawMessage) string {
	var scene excalidrawScene
	if err := json.Unmarshal(raw, &scene); err != nil {
		return ""
	}
	labels := map[string]string{}
	byID := map[string]excalidrawElement{}
	for _, element := range scene.Elements {
		if element.IsDeleted {
			continue
		}
		byID[element.ID] = element
		if element.Type == "text" && element.ContainerID != "" {
			labels[element.ContainerID] = oneLine(element.Text)
		}
	}
	nameOf := func(id string) string {
		element, ok := byID[id]
		if !ok {
			return ""
		}
		if label := labels[id]; label != "" {
			return "«" + label + "»"
		}
		if element.Name != "" {
			return "«" + element.Name + "»"
		}
		return "без подписи"
	}

	elements := make([]excalidrawElement, 0, len(byID))
	for _, element := range byID {
		elements = append(elements, element)
	}
	sort.Slice(elements, func(i, j int) bool {
		if elements[i].Y != elements[j].Y {
			return elements[i].Y < elements[j].Y
		}
		return elements[i].X < elements[j].X
	})

	var shapes, links, texts []string
	unnamed, sketches := 0, 0
	for _, element := range elements {
		switch {
		case shapeTypes[element.Type]:
			if name := nameOf(element.ID); name != "без подписи" {
				shapes = append(shapes, name)
			} else {
				unnamed++
			}
		case element.Type == "arrow" || element.Type == "line":
			from, to := "", ""
			if element.StartBinding != nil {
				from = nameOf(element.StartBinding.ElementID)
			}
			if element.EndBinding != nil {
				to = nameOf(element.EndBinding.ElementID)
			}
			if from == "" && to == "" && labels[element.ID] == "" {
				continue
			}
			link := fmt.Sprintf("%s → %s", orUnknown(from), orUnknown(to))
			if label := labels[element.ID]; label != "" {
				link += " (" + label + ")"
			}
			links = append(links, link)
		case element.Type == "text" && element.ContainerID == "":
			texts = append(texts, "«"+oneLine(element.Text)+"»")
		case element.Type == "freedraw":
			sketches++
		}
	}

	var description strings.Builder
	if len(shapes) > 0 {
		fmt.Fprintf(&description, "Блоки: %s.\n", strings.Join(shapes, ", "))
	}
	if unnamed > 0 {
		fmt.Fprintf(&description, "Фигур без подписи: %d.\n", unnamed)
	}
	if len(links) > 0 {
		fmt.Fprintf(&description, "Связи: %s.\n", strings.Join(links, "; "))
	}
	if len(texts) > 0 {
		fmt.Fprintf(&description, "Надписи: %s.\n", strings.Join(texts, ", "))
	}
	if sketches > 0 {
		fmt.Fprintf(&description, "Рисунков от руки: %d.\n", sketches)
	}
	return truncate(strings.TrimSpace(description.String()), maxDrawingTextRunes)
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func orUnknown(name string) string {
	if name == "" {
		return "?"
	}
	return name
}

// describeDrawings joins the schemes of a capture for the prompt.
func describeDrawings(scenes []json.RawMessage) []string {
	result := make([]string, 0, len(scenes))
	for _, scene := range scenes {
		if text := describeDrawing(scene); text != "" && utf8.RuneCountInString(text) > 0 {
			result = append(result, text)
		}
	}
	return result
}

// drawingTitle names a note kept from schemes alone.
func drawingTitle(language string) string {
	if language == "en" {
		return "Scheme"
	}
	return "Схема"
}

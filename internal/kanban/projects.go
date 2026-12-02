package kanban

import (
	"net/http"

	"github.com/jackc/pgx/v5"

	"ordeus/backend/internal/auth"
	"ordeus/backend/internal/httpjson"
)

type Project struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

func (h *handler) listProjects(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := h.store.pool.Query(ctx, `
		SELECT id::text, title FROM kanban_projects WHERE user_id = $1 ORDER BY lower(title), id`,
		auth.UserID(ctx))
	if err != nil {
		fail(w, r, err)
		return
	}
	projects, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Project])
	if err != nil {
		fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusOK, projects)
}

func (h *handler) createProject(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title string `json:"title"`
	}
	if !httpjson.Bind(w, r, &input) || !validTitle(w, &input.Title) {
		return
	}
	ctx := r.Context()
	userID := auth.UserID(ctx)
	project := Project{Title: input.Title}
	err := pgx.BeginFunc(ctx, h.store.pool, func(tx pgx.Tx) error {
		var language string
		if err := tx.QueryRow(ctx, `SELECT language FROM users WHERE id = $1`, userID).Scan(&language); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO kanban_projects (user_id, title) VALUES ($1, $2) RETURNING id::text`,
			userID, input.Title).Scan(&project.ID); err != nil {
			return err
		}
		return auth.InsertDefaultTaskColumns(ctx, tx, userID, language, &project.ID)
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusCreated, project)
}

func (h *handler) renameProject(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title string `json:"title"`
	}
	id, ok := httpjson.PathID(w, r)
	if !ok || !httpjson.Bind(w, r, &input) || !validTitle(w, &input.Title) {
		return
	}
	tag, err := h.store.pool.Exec(r.Context(), `
		UPDATE kanban_projects SET title = $3 WHERE id = $1 AND user_id = $2`,
		id, auth.UserID(r.Context()), input.Title)
	finish(w, r, requireRow(tag.RowsAffected(), err))
}

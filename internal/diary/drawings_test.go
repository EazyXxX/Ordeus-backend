package diary

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const sampleScene = `{
	"type": "excalidraw",
	"elements": [
		{"id": "a", "type": "rectangle", "x": 0, "y": 0},
		{"id": "ta", "type": "text", "text": "Идея", "containerId": "a", "x": 0, "y": 0},
		{"id": "b", "type": "ellipse", "x": 300, "y": 0},
		{"id": "tb", "type": "text", "text": "Прототип\nв Figma", "containerId": "b", "x": 300, "y": 0},
		{"id": "c", "type": "diamond", "x": 0, "y": 200},
		{"id": "arrow", "type": "arrow", "x": 100, "y": 0, "startBinding": {"elementId": "a"}, "endBinding": {"elementId": "b"}},
		{"id": "tarrow", "type": "text", "text": "неделя", "containerId": "arrow", "x": 100, "y": 0},
		{"id": "note", "type": "text", "text": "Не забыть про тесты", "x": 0, "y": 400},
		{"id": "gone", "type": "rectangle", "isDeleted": true, "x": 0, "y": 0},
		{"id": "pen", "type": "freedraw", "x": 0, "y": 500}
	]
}`

func TestDescribeDrawing(t *testing.T) {
	got := describeDrawing(json.RawMessage(sampleScene))
	for _, part := range []string{
		"Блоки: «Идея», «Прототип в Figma».",
		"Фигур без подписи: 1.",
		"Связи: «Идея» → «Прототип в Figma» (неделя).",
		"Надписи: «Не забыть про тесты».",
		"Рисунков от руки: 1.",
	} {
		if !strings.Contains(got, part) {
			t.Errorf("description lacks %q:\n%s", part, got)
		}
	}
}

func TestDrawingInputProblem(t *testing.T) {
	good := drawingInput{Scene: json.RawMessage(sampleScene), Preview: "<svg></svg>"}
	if problem := good.problem(); problem != "" {
		t.Errorf("a good drawing is refused: %s", problem)
	}
	for name, input := range map[string]drawingInput{
		"not a scene":  {Scene: json.RawMessage(`{"type":"other"}`), Preview: "<svg/>"},
		"broken json":  {Scene: json.RawMessage(`{`), Preview: "<svg/>"},
		"html preview": {Scene: json.RawMessage(sampleScene), Preview: "<script>alert(1)</script>"},
		"no scene":     {Preview: "<svg/>"},
	} {
		if input.problem() == "" {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestBuildPromptCarriesDrawings(t *testing.T) {
	prompt := buildPrompt("", "2026-11-12", organizerContext{}, attachments{drawings: []string{"Блоки: «Идея»."}}, false)
	if !strings.Contains(prompt, "<drawing 1>\nБлоки: «Идея».\n</drawing>") {
		t.Errorf("prompt:\n%s", prompt)
	}
}

// blankModel answers with a note that has everything but a body.
type blankModel struct{}

func (blankModel) Structured(_ context.Context, _, _, _ string, _, target any) error {
	target.(*plan).Notes = []plannedNote{{Title: "", Folder: "Проекты", Tags: []string{"план"}}}
	return nil
}

func TestOrganizeDescribesASchemeTheModelLeftBlank(t *testing.T) {
	got, err := organize(context.Background(), blankModel{}, "", "2026-11-12", organizerContext{},
		attachments{drawings: []string{"Блоки: «Идея»."}})
	if err != nil {
		t.Fatal(err)
	}
	note := got.Notes[0]
	if note.Body != "Блоки: «Идея»." || note.Folder != "Проекты" || len(note.Tags) != 1 {
		t.Errorf("note = %+v", note)
	}
	if note.Title != "Схема" {
		t.Errorf("title = %q", note.Title)
	}
}

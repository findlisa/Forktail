package api

import (
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"

	"forktail/internal/skills"
)

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgMgr.Get()
	list, err := skills.List(s.cfgMgr.SkillsDir(), cfg.DisabledSkills)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []skills.Skill{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"skills":    list,
		"templates": skills.BuiltinPromptTemplates(),
		"skillsDir": s.cfgMgr.SkillsDir(),
	})
}

func (s *Server) handleCreateSkill(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		Content string `json:"content"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := skills.Save(s.cfgMgr.SkillsDir(), body.ID, body.Content)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg := s.cfgMgr.Get()
	list, _ := skills.List(s.cfgMgr.SkillsDir(), cfg.DisabledSkills)
	writeJSON(w, http.StatusCreated, map[string]any{
		"skill":  saved,
		"skills": list,
	})
}

func (s *Server) handleUpdateSkill(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Content *string `json:"content"`
		Enabled *bool   `json:"enabled"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Content != nil {
		if _, err := skills.Save(s.cfgMgr.SkillsDir(), id, *body.Content); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if body.Enabled != nil {
		cfg := s.cfgMgr.Get()
		nextDisabled := make([]string, 0, len(cfg.DisabledSkills)+1)
		for _, d := range cfg.DisabledSkills {
			if strings.TrimSpace(d) != "" && d != id {
				nextDisabled = append(nextDisabled, d)
			}
		}
		if !*body.Enabled && !slices.Contains(nextDisabled, id) {
			nextDisabled = append(nextDisabled, id)
		}
		cfg.DisabledSkills = nextDisabled
		if updated, err := s.cfgMgr.Update(cfg); err == nil {
			s.events.Publish("config.updated", updated)
		}
	}
	cfg := s.cfgMgr.Get()
	list, err := skills.List(s.cfgMgr.SkillsDir(), cfg.DisabledSkills)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"skills": list,
	})
}

func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	wasReset, err := skills.DeleteOrReset(s.cfgMgr.SkillsDir(), id)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "skill not found")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg := s.cfgMgr.Get()
	list, _ := skills.List(s.cfgMgr.SkillsDir(), cfg.DisabledSkills)
	writeJSON(w, http.StatusOK, map[string]any{
		"reset":  wasReset,
		"skills": list,
	})
}

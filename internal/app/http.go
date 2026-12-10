package app

import (
	"encoding/json"
	"net/http"
	"time"
)

// StatsSchema names the public stats document's version (docs/stats-api.md).
const StatsSchema = "revival-stats/v1"

// Stats is the public stats document: counts and game settings only, never
// names, addresses or anything else that identifies a player.
type Stats struct {
	Schema      string      `json:"schema"`
	Service     string      `json:"service"`
	GeneratedAt string      `json:"generated_at"`
	Games       []StatsGame `json:"games"`
}

type StatsGame struct {
	Slug             string       `json:"slug"`
	Name             string       `json:"name"`
	Platform         string       `json:"platform"`
	PlayersOnline    int          `json:"players_online"`
	PlayersInLobbies int          `json:"players_in_lobbies"`
	Lobbies          []StatsLobby `json:"lobbies"`
}

type StatsLobby struct {
	ID         string         `json:"id"`
	State      string         `json:"state"`
	Players    int            `json:"players"`
	MaxPlayers *int           `json:"max_players"`
	GameType   *string        `json:"game_type"`
	Map        *string        `json:"map"`
	Attributes map[string]any `json:"attributes"`
	StartedAt  *string        `json:"started_at"`
}

// Handler serves /healthz and /api/v1/stats.
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /api/v1/stats", func(w http.ResponseWriter, _ *http.Request) {
		body, err := json.Marshal(a.Stats(time.Now()))
		if err != nil {
			http.Error(w, "stats unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(append(body, '\n'))
	})
	return mux
}

// Stats snapshots every enabled title, in registration order. Each title's
// presence and matchmaking are read under their own locks; storage is not used.
func (a *App) Stats(now time.Time) Stats {
	doc := Stats{Schema: StatsSchema, Service: "angelware", GeneratedAt: rfc3339(now), Games: []StatsGame{}}
	for _, t := range a.titles {
		g := StatsGame{Slug: t.info.Key, Name: t.info.Name, Platform: t.info.Platform, Lobbies: []StatsLobby{}}
		if t.activity != nil {
			g.PlayersOnline = t.activity.Online()
			for _, r := range t.activity.Rooms() {
				l := StatsLobby{ID: r.ID, State: "waiting", Players: max(r.Players, 0), Attributes: map[string]any{}}
				if r.MaxPlayers > 0 {
					l.MaxPlayers = &r.MaxPlayers
				}
				if r.GameType != "" {
					l.GameType = &r.GameType
				}
				if r.Map != "" {
					l.Map = &r.Map
				}
				for k, v := range r.Attributes {
					l.Attributes[k] = v
				}
				if !r.StartedAt.IsZero() {
					l.State = "playing"
					started := rfc3339(r.StartedAt)
					l.StartedAt = &started
				}
				g.PlayersInLobbies += l.Players
				g.Lobbies = append(g.Lobbies, l)
			}
			// Room counts come from hosts' reports; never claim more players
			// in rooms than are signed in.
			g.PlayersInLobbies = min(g.PlayersInLobbies, g.PlayersOnline)
		}
		doc.Games = append(doc.Games, g)
	}
	return doc
}

func rfc3339(t time.Time) string { return t.UTC().Truncate(time.Second).Format(time.RFC3339) }

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"setlist/api/model"
	"setlist/api/repository/mocks"

	"github.com/jackc/pgx/v5"
	"go.uber.org/mock/gomock"
)

func ptr32(v int32) *int32    { return &v }
func ptrStr(v string) *string { return &v }

func TestSongService_Create(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockRepo := mocks.NewMockSongRepository(ctrl)
	svc := SongService{SongRepo: mockRepo}
	ctx := context.Background()
	bandID := 1

	duration := 180
	tempo := 120
	key := "Am"
	lyrics := "La la la"
	payload := CreateSongPayload{
		Title:           "New Song",
		DurationSeconds: &duration,
		Tempo:           &tempo,
		SongKey:         &key,
		Lyrics:          &lyrics,
	}

	expectedSong := model.Song{
		BandID:          bandID,
		Title:           payload.Title,
		DurationSeconds: ptr32(int32(duration)),
		Tempo:           ptr32(int32(tempo)),
		SongKey:         ptrStr(key),
		Lyrics:          ptrStr(lyrics),
		Instrumentation: json.RawMessage("null"),
	}

	mockRepo.EXPECT().
		CreateSong(ctx, expectedSong).
		Return(model.Song{ID: 10, Title: "New Song"}, nil)

	created, err := svc.Create(ctx, payload, bandID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if created.ID != 10 {
		t.Errorf("expected ID 10, got %d", created.ID)
	}
}

func TestSongService_GetByID(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockRepo := mocks.NewMockSongRepository(ctrl)
	svc := SongService{SongRepo: mockRepo}
	ctx := context.Background()

	songID := 10
	bandID := 1
	expectedSong := model.Song{ID: songID, BandID: bandID, Title: "My Song"}

	t.Run("Found", func(t *testing.T) {
		mockRepo.EXPECT().GetSongByID(ctx, songID, bandID).Return(expectedSong, nil)

		song, err := svc.GetByID(ctx, songID, bandID)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if song.Title != expectedSong.Title {
			t.Errorf("expected title %s, got %s", expectedSong.Title, song.Title)
		}
	})

	t.Run("NotFound", func(t *testing.T) {
		mockRepo.EXPECT().GetSongByID(ctx, songID, bandID).Return(model.Song{}, errors.New("not found"))

		_, err := svc.GetByID(ctx, songID, bandID)
		if err == nil {
			t.Errorf("expected error, got nil")
		}
	})
}

func TestSongService_Update(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockRepo := mocks.NewMockSongRepository(ctrl)
	svc := SongService{SongRepo: mockRepo}
	ctx := context.Background()

	songID := 10
	bandID := 1
	newTitle := "Updated Title"
	payload := UpdateSongPayload{
		Title: newTitle,
	}

	expectedSong := model.Song{
		ID:              songID,
		BandID:          bandID,
		Title:           newTitle,
		Instrumentation: json.RawMessage("null"), // Default null if not provided
	}

	mockRepo.EXPECT().UpdateSong(ctx, expectedSong).Return(expectedSong, nil)

	updated, err := svc.Update(ctx, songID, bandID, payload)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if updated.Title != newTitle {
		t.Errorf("expected title %s, got %s", newTitle, updated.Title)
	}
}

func TestSongService_SoftDelete(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockRepo := mocks.NewMockSongRepository(ctrl)
	svc := SongService{SongRepo: mockRepo}
	ctx := context.Background()

	songID := 10
	bandID := 1

	mockRepo.EXPECT().SoftDeleteSong(ctx, songID, bandID).Return(nil)

	err := svc.SoftDelete(ctx, songID, bandID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSongService_GetAllForBand(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockRepo := mocks.NewMockSongRepository(ctrl)
	svc := SongService{SongRepo: mockRepo}
	ctx := context.Background()
	bandID := 1

	expectedSongs := []model.Song{
		{ID: 1, Title: "Song 1"},
		{ID: 2, Title: "Song 2"},
	}

	mockRepo.EXPECT().GetAllSongsByBandID(ctx, bandID).Return(expectedSongs, nil)

	songs, err := svc.GetAllForBand(ctx, bandID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(songs) != 2 {
		t.Errorf("expected 2 songs, got %d", len(songs))
	}
}

func TestSongService_Create_Validation(t *testing.T) {
	svc := SongService{}
	ctx := context.Background()

	_, err := svc.Create(ctx, CreateSongPayload{Title: ""}, 1)
	if !errors.Is(err, ErrSongTitleRequired) {
		t.Fatalf("expected ErrSongTitleRequired, got %v", err)
	}
}

func TestSongService_GetByID_NotFoundSentinel(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockRepo := mocks.NewMockSongRepository(ctrl)
	svc := SongService{SongRepo: mockRepo}
	ctx := context.Background()

	mockRepo.EXPECT().GetSongByID(ctx, 10, 1).Return(model.Song{}, pgx.ErrNoRows)

	_, err := svc.GetByID(ctx, 10, 1)
	if !errors.Is(err, ErrSongNotFound) {
		t.Fatalf("expected ErrSongNotFound, got %v", err)
	}
}

func TestSongService_Update_Errors(t *testing.T) {
	ctx := context.Background()

	t.Run("rejects empty title", func(t *testing.T) {
		svc := SongService{}
		_, err := svc.Update(ctx, 10, 1, UpdateSongPayload{Title: ""})
		if !errors.Is(err, ErrSongTitleRequired) {
			t.Fatalf("expected ErrSongTitleRequired, got %v", err)
		}
	})

	t.Run("returns ErrSongNotFound when song is not in band", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockRepo := mocks.NewMockSongRepository(ctrl)
		svc := SongService{SongRepo: mockRepo}

		mockRepo.EXPECT().UpdateSong(ctx, gomock.Any()).Return(model.Song{}, pgx.ErrNoRows)

		_, err := svc.Update(ctx, 10, 1, UpdateSongPayload{Title: "Title"})
		if !errors.Is(err, ErrSongNotFound) {
			t.Fatalf("expected ErrSongNotFound, got %v", err)
		}
	})

	t.Run("propagates unexpected repository errors", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockRepo := mocks.NewMockSongRepository(ctrl)
		svc := SongService{SongRepo: mockRepo}

		dbErr := errors.New("connection lost")
		mockRepo.EXPECT().UpdateSong(ctx, gomock.Any()).Return(model.Song{}, dbErr)

		_, err := svc.Update(ctx, 10, 1, UpdateSongPayload{Title: "Title"})
		if !errors.Is(err, dbErr) {
			t.Fatalf("expected raw db error, got %v", err)
		}
	})
}

func TestSongService_SoftDelete_NotFound(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockRepo := mocks.NewMockSongRepository(ctrl)
	svc := SongService{SongRepo: mockRepo}
	ctx := context.Background()

	// The repository signals a missing row with database/sql's sentinel.
	mockRepo.EXPECT().SoftDeleteSong(ctx, 10, 1).Return(sql.ErrNoRows)

	if err := svc.SoftDelete(ctx, 10, 1); !errors.Is(err, ErrSongNotFound) {
		t.Fatalf("expected ErrSongNotFound, got %v", err)
	}
}

func TestSongService_Energy(t *testing.T) {
	ctx := context.Background()

	operations := []struct {
		name   string
		expect func(*mocks.MockSongRepository) *gomock.Call
		save   func(SongService, CreateSongPayload) (model.Song, error)
	}{
		{
			"create",
			func(m *mocks.MockSongRepository) *gomock.Call { return m.EXPECT().CreateSong(ctx, gomock.Any()) },
			func(s SongService, p CreateSongPayload) (model.Song, error) { return s.Create(ctx, p, 1) },
		},
		{
			"update",
			func(m *mocks.MockSongRepository) *gomock.Call { return m.EXPECT().UpdateSong(ctx, gomock.Any()) },
			func(s SongService, p CreateSongPayload) (model.Song, error) { return s.Update(ctx, 10, 1, p) },
		},
	}

	cases := []struct {
		name string
		body string
		want *string
	}{
		{"absent", `{"title":"Song"}`, nil},
		{"null", `{"title":"Song","energy":null}`, nil},
		{"empty", `{"title":"Song","energy":""}`, nil},
		{"calme", `{"title":"Song","energy":"calme"}`, ptrStr("calme")},
		{"modéré", `{"title":"Song","energy":"modéré"}`, ptrStr("modéré")},
		{"intense", `{"title":"Song","energy":"intense"}`, ptrStr("intense")},
	}

	for _, op := range operations {
		for _, tc := range cases {
			t.Run(op.name+"/"+tc.name, func(t *testing.T) {
				var payload CreateSongPayload
				if err := json.Unmarshal([]byte(tc.body), &payload); err != nil {
					t.Fatalf("invalid payload: %v", err)
				}

				mockRepo := mocks.NewMockSongRepository(gomock.NewController(t))
				op.expect(mockRepo).DoAndReturn(func(_ context.Context, song model.Song) (model.Song, error) {
					return song, nil
				})

				saved, err := op.save(SongService{SongRepo: mockRepo}, payload)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if (saved.Energy == nil) != (tc.want == nil) || (tc.want != nil && *saved.Energy != *tc.want) {
					t.Errorf("unexpected energy: got %v, want %v", saved.Energy, tc.want)
				}
			})
		}

		t.Run(op.name+"/unknown", func(t *testing.T) {
			// No expectation: any repository call fails the test.
			mockRepo := mocks.NewMockSongRepository(gomock.NewController(t))

			_, err := op.save(SongService{SongRepo: mockRepo}, CreateSongPayload{Title: "Song", Energy: ptrStr("fort")})
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("expected ValidationError, got %v", err)
			}
		})
	}
}

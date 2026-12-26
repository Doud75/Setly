package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"setlist/api/model"
	"setlist/api/repository/mocks"

	"github.com/redis/go-redis/v9"
	"go.uber.org/mock/gomock"
)

func requireValidationError(t *testing.T, err error) {
	t.Helper()
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("ValidationError attendue, reçu %v", err)
	}
}

// Des « é » : deux octets chacun, mais un seul caractère pour PostgreSQL.
func text(length int) string { return strings.Repeat("é", length) }

func textPtr(length int) *string {
	s := text(length)
	return &s
}

// offlineRedis ne répond jamais : les écritures de cache échouent sans bloquer le service.
func offlineRedis(t *testing.T) *redis.Client {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	t.Cleanup(func() { client.Close() })
	return client
}

func TestSongService_MaxLengths(t *testing.T) {
	ctx := context.Background()
	limit := CreateSongPayload{Title: text(255), AlbumName: textPtr(255), SongKey: textPtr(10)}

	// Sans dépôt : un appel à la base ferait paniquer le test.
	for name, change := range map[string]func(*CreateSongPayload){
		"titre":    func(p *CreateSongPayload) { p.Title = text(256) },
		"album":    func(p *CreateSongPayload) { p.AlbumName = textPtr(256) },
		"tonalité": func(p *CreateSongPayload) { p.SongKey = textPtr(11) },
	} {
		t.Run(name, func(t *testing.T) {
			payload := limit
			change(&payload)
			_, err := SongService{}.Create(ctx, payload, 1)
			requireValidationError(t, err)
			_, err = SongService{}.Update(ctx, 1, 1, payload)
			requireValidationError(t, err)
		})
	}

	t.Run("accepte la longueur maximale", func(t *testing.T) {
		repo := mocks.NewMockSongRepository(gomock.NewController(t))
		repo.EXPECT().CreateSong(ctx, gomock.Any()).Return(model.Song{}, nil)
		repo.EXPECT().UpdateSong(ctx, gomock.Any()).Return(model.Song{}, nil)
		svc := SongService{SongRepo: repo, Cache: offlineRedis(t)}
		if _, err := svc.Create(ctx, limit, 1); err != nil {
			t.Error(err)
		}
		if _, err := svc.Update(ctx, 1, 1, limit); err != nil {
			t.Error(err)
		}
	})
}

func TestSetlistService_MaxLengths(t *testing.T) {
	ctx := context.Background()
	tooLong := text(256)

	_, err := SetlistService{}.Create(ctx, CreateSetlistPayload{Name: tooLong, Color: "#ffffff"}, 1)
	requireValidationError(t, err)
	_, err = SetlistService{}.Duplicate(ctx, 1, 1, tooLong, "#ffffff")
	requireValidationError(t, err)

	repo := mocks.NewMockSetlistRepository(gomock.NewController(t))
	repo.EXPECT().GetSetlistByID(ctx, 1, 1).Return(model.Setlist{ID: 1}, nil).Times(2)
	svc := SetlistService{SetlistRepo: repo, Cache: offlineRedis(t)}
	_, err = svc.Update(ctx, 1, 1, UpdateSetlistPayload{Name: &tooLong})
	requireValidationError(t, err)

	repo.EXPECT().UpdateSetlist(ctx, model.Setlist{ID: 1, Name: text(255)}).Return(model.Setlist{}, nil)
	if _, err = svc.Update(ctx, 1, 1, UpdateSetlistPayload{Name: textPtr(255)}); err != nil {
		t.Error(err)
	}
}

func TestInterludeService_MaxLengths(t *testing.T) {
	ctx := context.Background()
	repo := mocks.NewMockInterludeRepository(gomock.NewController(t))
	repo.EXPECT().GetInterludeByID(ctx, 1, 1).Return(model.Interlude{ID: 1}, nil).AnyTimes()
	svc := InterludeService{InterludeRepo: repo}

	for name, p := range map[string]CreateInterludePayload{
		"titre":       {Title: text(256)},
		"intervenant": {Title: "Pause", Speaker: textPtr(101)},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.Create(ctx, p, 1)
			requireValidationError(t, err)
			_, err = svc.Update(ctx, 1, 1, UpdateInterludePayload(p))
			requireValidationError(t, err)
		})
	}

	repo.EXPECT().CreateInterlude(ctx, gomock.Any()).Return(model.Interlude{}, nil)
	if _, err := svc.Create(ctx, CreateInterludePayload{Title: text(255), Speaker: textPtr(100)}, 1); err != nil {
		t.Error(err)
	}
}

func TestUserService_CreateBand_MaxLength(t *testing.T) {
	ctx := context.Background()
	_, err := UserService{}.CreateBand(ctx, text(101), 7)
	requireValidationError(t, err)

	repo := mocks.NewMockUserRepository(gomock.NewController(t))
	repo.EXPECT().CreateBand(ctx, text(100), 7).Return(model.Band{ID: 1}, nil)
	repo.EXPECT().FindBandsWithRoleByUserID(ctx, 7).Return(nil, nil)
	if _, err := (UserService{UserRepo: repo}).CreateBand(ctx, text(100), 7); err != nil {
		t.Error(err)
	}
}

func TestRequiredFields_RejectBlanks(t *testing.T) {
	ctx := context.Background()
	const blank = " \t "

	_, err := SongService{}.Create(ctx, CreateSongPayload{Title: blank}, 1)
	if !errors.Is(err, ErrSongTitleRequired) {
		t.Errorf("chanson : %v", err)
	}
	_, err = SetlistService{}.Create(ctx, CreateSetlistPayload{Name: blank, Color: "#ffffff"}, 1)
	if !errors.Is(err, ErrSetlistNameRequired) {
		t.Errorf("setlist : %v", err)
	}
	_, err = InterludeService{}.Create(ctx, CreateInterludePayload{Title: blank}, 1)
	if !errors.Is(err, ErrInterludeTitleRequired) {
		t.Errorf("interlude : %v", err)
	}
	_, err = UserService{}.CreateBand(ctx, blank, 7)
	if !errors.Is(err, ErrBandNameRequired) {
		t.Errorf("groupe : %v", err)
	}
}

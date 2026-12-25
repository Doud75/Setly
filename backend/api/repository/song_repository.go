package repository

import (
	"context"
	"database/sql"
	"setlist/api/model"

	"github.com/jackc/pgx/v5/pgxpool"
)

type SongRepository interface {
	CreateSong(ctx context.Context, song model.Song) (model.Song, error)
	GetAllSongsByBandID(ctx context.Context, bandID int) ([]model.Song, error)
	GetSongByID(ctx context.Context, id int, bandID int) (model.Song, error)
	UpdateSong(ctx context.Context, song model.Song) (model.Song, error)
	SoftDeleteSong(ctx context.Context, id int, bandID int) error
}

type PgSongRepository struct {
	DB *pgxpool.Pool
}

func (r PgSongRepository) CreateSong(ctx context.Context, song model.Song) (model.Song, error) {
	query := `
		INSERT INTO songs (
			band_id, title, duration_seconds, tempo, song_key, lyrics, album_name, instrumentation, links, energy
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id, created_at
	`
	err := r.DB.QueryRow(ctx, query,
		song.BandID,
		song.Title,
		song.DurationSeconds,
		song.Tempo,
		song.SongKey,
		song.Lyrics,
		song.AlbumName,
		song.Instrumentation,
		song.Links,
		song.Energy,
	).Scan(&song.ID, &song.CreatedAt)

	return song, err
}

func (r PgSongRepository) GetAllSongsByBandID(ctx context.Context, bandID int) ([]model.Song, error) {
	songs := make([]model.Song, 0)
	query := `SELECT id, title, album_name, duration_seconds, tempo, song_key, links, energy FROM songs WHERE band_id = $1 AND is_deleted = FALSE ORDER BY album_name ASC, title ASC`

	rows, err := r.DB.Query(ctx, query, bandID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var song model.Song
		if err := rows.Scan(&song.ID, &song.Title, &song.AlbumName, &song.DurationSeconds, &song.Tempo, &song.SongKey, &song.Links, &song.Energy); err != nil {
			return nil, err
		}
		songs = append(songs, song)
	}
	return songs, rows.Err()
}

func (r PgSongRepository) GetSongByID(ctx context.Context, id int, bandID int) (model.Song, error) {
	var song model.Song
	query := `
		SELECT 
			id, band_id, title, duration_seconds, tempo, song_key, lyrics, album_name, instrumentation, links, energy, created_at
		FROM songs 
		WHERE id = $1 AND band_id = $2 AND is_deleted = FALSE
	`
	err := r.DB.QueryRow(ctx, query, id, bandID).Scan(
		&song.ID, &song.BandID, &song.Title, &song.DurationSeconds, &song.Tempo, &song.SongKey, &song.Lyrics,
		&song.AlbumName, &song.Instrumentation, &song.Links, &song.Energy, &song.CreatedAt,
	)
	return song, err
}

func (r PgSongRepository) UpdateSong(ctx context.Context, song model.Song) (model.Song, error) {
	query := `
		UPDATE songs SET
			title = $1, duration_seconds = $2, tempo = $3, song_key = $4, lyrics = $5,
			album_name = $6, instrumentation = $7, links = $8, energy = $9, updated_at = NOW()
		WHERE id = $10 AND band_id = $11
		RETURNING id, created_at, updated_at
	`
	err := r.DB.QueryRow(ctx, query,
		song.Title, song.DurationSeconds, song.Tempo, song.SongKey, song.Lyrics,
		song.AlbumName, song.Instrumentation, song.Links, song.Energy,
		song.ID, song.BandID,
	).Scan(&song.ID, &song.CreatedAt, &song.CreatedAt)

	return song, err
}

func (r PgSongRepository) SoftDeleteSong(ctx context.Context, id int, bandID int) error {
	query := `UPDATE songs SET is_deleted = TRUE WHERE id = $1 AND band_id = $2`
	cmdTag, err := r.DB.Exec(ctx, query, id, bandID)
	if err != nil {
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return sql.ErrNoRows
	}
	return nil
}

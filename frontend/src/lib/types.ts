export type SongEnergy = 'calme' | 'modéré' | 'intense';

export type Song = {
    id: number;
    title: string;
    album_name: string | null;
    song_key: string | null;
    duration_seconds: number | null;
    tempo: number | null;
    lyrics: string | null;
    links: string | null;
    energy: SongEnergy | null;
};

export type Interlude = {
    id: number;
    title: string;
    speaker: string | null;
    script: string | null;
    duration_seconds: number | null;
};


type SetlistItemBase = {
    id: number;
    position: number;
    title: string | null;
    duration_seconds: number | null;
    notes: string | null;
    transition_duration_seconds: number;
};

export type SetlistSongItem = SetlistItemBase & {
    item_type: 'song';
    song_id: number | null;
    tempo: number | null;
    song_key: string | null;
    links: string | null;
};

export type SetlistInterludeItem = SetlistItemBase & {
    item_type: 'interlude';
    interlude_id: number | null;
    speaker: string | null;
    script: string | null;
};

export type SetlistItem = SetlistSongItem | SetlistInterludeItem;

export type SetlistSummary = {
    id: number;
    name: string;
    color: string;
    is_archived: boolean;
    created_at: string;
};

export type SetlistDetails = SetlistSummary & {
    items: SetlistItem[];
};

export type SongPayload = {
    title: string | null;
    album_name: string | null;
    song_key: string | null;
    duration_seconds: number | null;
    tempo: number | null;
    lyrics: string | null;
    links: string | null;
    energy: SongEnergy | null;
};

export type BandMember = {
    id: number;
    username: string;
    role: string;
};

/** Invitation vue par la personne invitée. `invited_by` est nul si ce compte n'existe plus. */
export type ReceivedInvitation = {
    id: number;
    band_name: string;
    invited_by: string | null;
};

/** Invitation en attente vue par les admins du groupe. */
export type PendingInvitation = {
    id: number;
    username: string;
    created_at: string;
};

export type ApiError = {
    error: string;
    code?: string;
};

export type ApiToken = {
    id: number;
    name: string;
    prefix: string;
    scopes: string[];
    expires_at: string | null;
    last_used_at: string | null;
    created_at: string;
};

// Seule la réponse de création porte le token en clair.
export type CreatedApiToken = ApiToken & { token: string };

export type LoginMethods = {
    has_password: boolean;
    identities: { provider: string; email: string | null; created_at: string }[];
};

// `email` est confirmé ; `pending_email` attend un clic sur le lien envoyé.
export type EmailStatus = {
    email: string | null;
    pending_email: string | null;
    /** Compte créé par un admin : l'adresse part au premier changement de mot de passe. */
    removed_on_password_change?: boolean;
};

export type Passkey = {
    id: number;
    name: string;
    created_at: string;
    last_used_at: string | null;
};

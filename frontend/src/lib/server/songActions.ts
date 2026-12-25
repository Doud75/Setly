import type { RequestEvent } from '@sveltejs/kit';
import type { SongEnergy, SongPayload } from '$lib/types';

export async function extractSongData(event: RequestEvent, existingFormData?: FormData): Promise<SongPayload> {
    const data = existingFormData ?? await event.request.formData();

    const min = parseInt(data.get('dur_min')?.toString() || '0') || 0;
    const sec = parseInt(data.get('dur_sec')?.toString() || '0') || 0;
    const duration_seconds = (min === 0 && sec === 0) ? null : min * 60 + sec;

    return {
        title: data.get('title') as string,
        album_name: data.get('album_name')?.toString() || null,
        song_key: data.get('song_key')?.toString() || null,
        duration_seconds,
        tempo: Number(data.get('tempo')) || null,
        lyrics: data.get('lyrics')?.toString() || null,
        links: data.get('links')?.toString() || null,
        // Le backend valide la valeur et refuse tout ce qui n'est pas une énergie connue.
        energy: (data.get('energy')?.toString() || null) as SongEnergy | null
    };
}
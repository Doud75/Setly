import type { SongEnergy } from '$lib/types';

export const ENERGY_LABELS: Record<SongEnergy, string> = {
    calme: 'Calme',
    modéré: 'Modéré',
    intense: 'Intense'
};

export const ENERGY_OPTIONS = Object.entries(ENERGY_LABELS) as [SongEnergy, string][];

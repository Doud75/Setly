declare global {
	namespace App {
		interface Locals {
			user: {
				id: number;
				username: string;
				band_name: string;
				role: string;
				/** Email confirmé ? Absent si l'envoi d'emails n'est pas configuré. */
				has_email?: boolean;
			} | null;
			token: string | null;
			activeBandId: string | undefined;
		}
	}
	interface RequestInit {
		duplex?: 'half';
	}
}

export {};
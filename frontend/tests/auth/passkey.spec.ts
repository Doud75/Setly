import { test, expect, type Page } from '@playwright/test';

const PASSWORD = 'StrongPass1!';

/** Remplace le lecteur d'empreinte de l'appareil, propre à Chromium (protocole CDP). */
async function addAuthenticator(page: Page) {
	const client = await page.context().newCDPSession(page);
	await client.send('WebAuthn.enable');
	const { authenticatorId } = await client.send('WebAuthn.addVirtualAuthenticator', {
		options: {
			protocol: 'ctap2',
			transport: 'internal',
			hasResidentKey: true,
			hasUserVerification: true,
			isUserVerified: true,
			automaticPresenceSimulation: true
		}
	});
	return { client, authenticatorId };
}

async function signup(page: Page) {
	const username = `passkey_${Date.now()}`;
	await page.goto('/signup');
	await page.getByLabel("Nom d'utilisateur").fill(username);
	await page.getByLabel('Mot de passe', { exact: true }).fill(PASSWORD);
	await page.getByRole('button', { name: 'Créer mon compte' }).click();
	await page.waitForURL('/dashboard');
	return username;
}

async function addPasskey(page: Page, name: string, password = PASSWORD) {
	await page.goto('/settings/account');
	await page.getByLabel('Nom de la nouvelle passkey').fill(name);
	await page.locator('#passkey_current_password').fill(password);
	await page.getByRole('button', { name: 'Ajouter une passkey' }).click();
}

test.describe('Passkeys', () => {
	test.beforeEach(async ({ page }) => {
		// L'appareil virtuel accepterait aussitôt la suggestion du champ, sans attendre le bouton.
		await page.addInitScript(() => {
			if (!('PublicKeyCredential' in window)) return;
			PublicKeyCredential.isConditionalMediationAvailable = async () => false;
		});
	});

	test('ajouter, renommer, se connecter, puis supprimer', async ({ page }) => {
		const { client, authenticatorId } = await addAuthenticator(page);
		await signup(page);

		await addPasskey(page, 'Appareil de test');
		await expect(page.getByText('La passkey « Appareil de test » est ajoutée.')).toBeVisible();
		const list = page.getByRole('list', { name: 'Passkeys' });
		await expect(list.getByText('Jamais utilisée')).toBeVisible();
		await expect(page.getByText('La passkey de ce compte permettra')).toBeVisible();

		await page.getByRole('button', { name: 'Renommer Appareil de test' }).click();
		await page.getByLabel('Nom', { exact: true }).fill('Mon appareil');
		await page.getByRole('button', { name: 'Renommer', exact: true }).click();
		await expect(list.getByText('Mon appareil')).toBeVisible();

		await page.context().clearCookies();
		await page.goto('/login');
		await page.getByRole('button', { name: 'Se connecter avec une passkey' }).click();
		await page.waitForURL('/dashboard');

		await page.goto('/settings/account');
		await expect(list.getByText(/Dernière utilisation le/)).toBeVisible();
		await page.getByRole('button', { name: 'Supprimer Mon appareil' }).click();
		await page.locator('#delete_passkey_current_password').fill(PASSWORD);
		await page.getByRole('button', { name: 'Supprimer', exact: true }).click();
		await expect(page.getByText('Aucune passkey.')).toBeVisible();

		// L'appareil la garde, mais Setly ne l'accepte plus.
		const { credentials } = await client.send('WebAuthn.getCredentials', { authenticatorId });
		expect(credentials).toHaveLength(1);
		await page.context().clearCookies();
		await page.goto('/login');
		await page.getByRole('button', { name: 'Se connecter avec une passkey' }).click();
		await expect(page.getByRole('alert')).toBeVisible();
		await expect(page).toHaveURL('/login');
	});

	test("un mauvais mot de passe n'ajoute rien", async ({ page }) => {
		const { client, authenticatorId } = await addAuthenticator(page);
		await signup(page);
		await addPasskey(page, 'Appareil de test', 'MauvaisMotDePasse1!');
		await expect(page.locator('#passkeys').getByRole('alert')).toBeVisible();
		await expect(page.getByText('Aucune passkey.')).toBeVisible();
		const { credentials } = await client.send('WebAuthn.getCredentials', { authenticatorId });
		expect(credentials).toHaveLength(0);
	});

	test('la proposition suit la connexion par mot de passe, une seule fois', async ({ page }) => {
		await addAuthenticator(page);
		const username = await signup(page);
		const prompt = page.getByRole('complementary', { name: 'Passkey' });

		for (const expected of [1, 0]) {
			await page.context().clearCookies();
			await page.goto('/login');
			await page.getByLabel("Nom d'utilisateur").fill(username);
			await page.locator('#password').fill(PASSWORD);
			await page.getByRole('button', { name: 'Se connecter', exact: true }).click();
			await page.waitForURL('/dashboard');
			await expect(prompt).toHaveCount(expected);
			if (expected) await page.getByRole('button', { name: 'Non merci' }).click();
		}
	});

	test('sans WebAuthn, la connexion classique fonctionne', async ({ page }) => {
		await page.addInitScript(() => Reflect.deleteProperty(window, 'PublicKeyCredential'));
		await page.goto('/login');
		await page.getByLabel("Nom d'utilisateur").fill('testuser');
		await page.locator('#password').fill('password123');
		await expect(page.getByRole('button', { name: /passkey/ })).toHaveCount(0);
		await page.getByRole('button', { name: 'Se connecter', exact: true }).click();
		await page.waitForURL('/');
	});
});

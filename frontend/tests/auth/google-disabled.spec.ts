import { test, expect } from '@playwright/test';

// L'environnement de test n'a aucune variable GOOGLE_*.
test.describe('Connexion Google non configurée', () => {
	for (const path of ['/login', '/signup']) {
		test(`aucun bouton Google sur ${path}`, async ({ page }) => {
			await page.goto(path);
			await expect(page.getByLabel("Nom d'utilisateur")).toBeVisible();
			await expect(page.getByRole('button', { name: /Google/ })).toHaveCount(0);
		});
	}

	test('la connexion classique et le compte restent inchangés', async ({ page }) => {
		await page.goto('/login');
		await page.getByLabel("Nom d'utilisateur").fill('testuser');
		await page.locator('#password').fill('password123');
		await page.getByRole('button', { name: 'Se connecter', exact: true }).click();
		await page.waitForURL('/');

		await page.goto('/settings/account');
		await expect(page.getByLabel('Ancien mot de passe')).toBeVisible();
		await expect(page.getByRole('button', { name: /Google/ })).toHaveCount(0);
	});

	test('le retour de Google répond 404', async ({ request }) => {
		const response = await request.get('/auth/google/callback?code=x&state=y');
		expect(response.status()).toBe(404);
	});
});

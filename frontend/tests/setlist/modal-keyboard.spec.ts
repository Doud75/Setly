import { test, expect, type Page } from '@playwright/test';

async function openSetlist(page: Page) {
	await page.goto('/login');
	await page.getByLabel("Nom d'utilisateur").fill('testuser');
	await page.locator('#password').fill('password123');
	await page.getByRole('button', { name: 'Se connecter', exact: true }).click();
	await page.waitForURL('/');

	const name = `Modal Keyboard ${Date.now()}`;
	const response = await page.request.post('/api/setlist', { data: { name, color: '#ff00ff' } });
	expect(response.ok()).toBeTruthy();
	const { id } = await response.json();
	const item = await page.request.post(`/api/setlist/${id}/items`, {
		data: { item_type: 'song', item_id: 1 }
	});
	expect(item.ok()).toBeTruthy();

	await page.goto(`/setlist/${id}`, { waitUntil: 'networkidle' });
	await expect(page.getByRole('heading', { name })).toBeVisible();
}

test.describe('Modales au clavier', () => {
	test.beforeEach(({ page }) => openSetlist(page));

	test('ouverte depuis le menu : Tab boucle, Échap ferme et rend le focus au menu', async ({
		page
	}) => {
		const menu = page.getByRole('button', { name: "Ouvrir le menu d'actions" });
		await menu.press('Enter');
		await page.getByRole('menuitem', { name: 'Dupliquer' }).press('Enter');

		const dialog = page.getByRole('dialog', { name: 'Dupliquer la setlist' });
		const first = dialog.getByLabel('Nouveau nom');
		const last = dialog.getByRole('button', { name: 'Créer la copie' });
		await expect(first).toBeFocused();

		await page.keyboard.press('Shift+Tab');
		await expect(last).toBeFocused();
		await page.keyboard.press('Tab');
		await expect(first).toBeFocused();

		await page.keyboard.press('Tab');
		await expect(dialog.getByLabel('Nouvelle couleur')).toBeFocused();
		await page.keyboard.press('Tab');
		await expect(dialog.getByRole('button', { name: 'Annuler' })).toBeFocused();
		await page.keyboard.press('Tab');
		await expect(last).toBeFocused();
		await page.keyboard.press('Tab');
		await expect(first).toBeFocused();

		await page.keyboard.press('Escape');
		await expect(dialog).toBeHidden();
		await expect(menu).toBeFocused();
	});

	test('après un enregistrement, le focus revient au bouton qui a ouvert la modale', async ({
		page
	}) => {
		const edit = page.getByRole('button', { name: "Modifier l'élément" });
		await edit.press('Enter');

		const dialog = page.getByRole('dialog', { name: /Modifier la note/ });
		await expect(dialog.getByLabel('Notes')).toBeFocused();
		await page.keyboard.type('Au clavier');
		await page.keyboard.press('Tab');
		await page.keyboard.press('Tab');
		await page.keyboard.press('Enter');

		await expect(dialog).toBeHidden();
		await expect(page.getByText('Au clavier')).toBeVisible();
		await expect(edit).toBeFocused();
	});
});

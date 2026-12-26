import { test, expect, type Page } from '@playwright/test';

async function login(page: Page) {
    await page.goto('/login');
    await page.getByLabel("Nom d'utilisateur").fill('testuser');
    await page.locator('#password').fill('password123');
    await page.getByRole('button', { name: 'Se connecter', exact: true }).click();
    await page.waitForURL('/');
}

test.describe('Song Energy', () => {
    test('should tag a song, filter the library by energy, then remove the tag', async ({ page }) => {
        const title = `Energy Song ${Date.now()}`;
        const song = page.locator('li', { hasText: title });
        const untaggedSong = page.locator('li', { hasText: 'Song Title 1' });
        const filter = page.getByLabel('Filtrer par énergie');

        await login(page);

        // Créer une chanson taguée
        await page.goto('/song/new');
        await expect(page.getByLabel('Énergie (optionnelle)')).toHaveValue('');
        await page.getByLabel('Titre de la chanson').fill(title);
        await page.getByLabel('Énergie (optionnelle)').selectOption({ label: 'Intense' });
        await page.getByRole('button', { name: 'Créer la chanson' }).click();
        await page.waitForURL('/song');

        // La voir dans la bibliothèque
        await expect(song.getByText('Intense')).toBeVisible();
        await expect(untaggedSong).toBeVisible();
        await expect(untaggedSong.getByText('Énergie')).toHaveCount(0);
        await expect(filter).toHaveValue('');

        // Filtrer
        await filter.selectOption({ label: 'Intense' });
        await expect(song).toBeVisible();
        await expect(untaggedSong).toBeHidden();
        await expect(page.getByRole('heading', { name: 'Test Album' })).toBeHidden();

        await filter.selectOption({ label: 'Calme' });
        await expect(song).toBeHidden();
        await expect(page.getByText('Aucune chanson ne correspond à cette énergie.')).toBeVisible();
        await expect(page.getByText('Aucune chanson dans votre bibliothèque')).toBeHidden();

        await filter.selectOption({ label: 'Toutes' });
        await expect(untaggedSong).toBeVisible();

        // Retirer le tag
        await song.getByRole('link', { name: `Modifier ${title}` }).click();
        await expect(page.getByLabel('Énergie (optionnelle)')).toHaveValue('intense');
        await page.getByLabel('Énergie (optionnelle)').selectOption('');
        await page.getByRole('button', { name: 'Sauvegarder' }).click();
        await page.waitForURL('/song');

        await expect(song).toBeVisible();
        await expect(song.getByText('Intense')).toHaveCount(0);
    });
});

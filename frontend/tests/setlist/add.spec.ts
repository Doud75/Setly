import { test, expect, type Page } from '@playwright/test';

async function login(page: Page) {
    await page.goto('/login');
    await page.getByLabel("Nom d'utilisateur").fill('testuser');
    await page.locator('#password').fill('password123');
    await page.getByRole('button', { name: 'Se connecter', exact: true }).click();
    await page.waitForURL('/');
}

async function createEmptySetlist(page: Page): Promise<number> {
    const response = await page.request.post('/api/setlist', {
        data: {
            name: `Test Setlist ${Date.now()}`,
            color: '#00ff00'
        }
    });
    expect(response.ok()).toBeTruthy();
    const setlist = await response.json();
    return setlist.id;
}

const getLibraryContainer = (page: Page) => page.locator('div.lg\\:order-first');
const getSetlistContainer = (page: Page) => page.locator('div.lg\\:order-last');
const getSetlistItems = (page: Page) => getSetlistContainer(page).locator('ul[data-testid="setlist-items"] > li');


test.describe('Setlist Add Item Page', () => {
    let setlistId: number;
    let addUrl: string;

    test.beforeEach(async ({ page }) => {
        await login(page);
        setlistId = await createEmptySetlist(page);
        addUrl = `/setlist/${setlistId}/add`;
        await page.goto(addUrl);
        await expect(page.getByRole('heading', { name: /Construire la setlist :/ })).toBeVisible();
    });

    test('should display an empty setlist and the song library', async ({ page }) => {
        await expect(getSetlistContainer(page).getByText('Ajoutez des éléments depuis votre bibliothèque pour commencer.')).toBeVisible();
        await expect(getLibraryContainer(page).getByRole('button', { name: /Chansons \(\d+\)/ })).toBeVisible();
        await expect(getLibraryContainer(page).getByText('Song Title 1')).toBeVisible();
    });

    test('should add a song, then an interlude, and the order should be correct', async ({ page }) => {
        const library = getLibraryContainer(page);
        const setlistItems = getSetlistItems(page);

        await library.locator('li').filter({ hasText: 'Song Title 1' }).getByRole('button').click();
        await expect(setlistItems).toHaveCount(1);
        await expect(setlistItems.nth(0)).toContainText('Song Title 1');

        await library.locator('li').filter({ hasText: 'Another Song To Add' }).getByRole('button').click();
        await expect(setlistItems).toHaveCount(2);
        await expect(setlistItems.nth(1)).toContainText('Another Song To Add');

        await library.getByRole('button', { name: /Interludes \(\d+\)/ }).click();
        await library.locator('li').filter({ hasText: 'Interlude To Add' }).getByRole('button').click();

        await expect(setlistItems).toHaveCount(3);
        await expect(setlistItems.nth(0)).toContainText('Song Title 1');
        await expect(setlistItems.nth(1)).toContainText('Another Song To Add');
        await expect(setlistItems.nth(2)).toContainText('Interlude To Add');
    });

    test('should add items and allow reordering', async ({ page }) => {
        const library = getLibraryContainer(page);
        const setlistItems = getSetlistItems(page);

        await library.locator('li').filter({ hasText: 'Song Title 1' }).getByRole('button').click();
        await library.locator('li').filter({ hasText: 'Another Song To Add' }).getByRole('button').click();
        await library.getByRole('button', { name: /Interludes \(\d+\)/ }).click();
        await library.locator('li').filter({ hasText: 'Interlude To Add' }).getByRole('button').click();
        await expect(setlistItems).toHaveCount(3);

        const handle = setlistItems.filter({ hasText: 'Song Title 1' }).locator('[aria-label="Glisser pour réorganiser"]');
        const dropTarget = setlistItems.filter({ hasText: 'Interlude To Add' }).locator('[aria-label="Glisser pour réorganiser"]');

        await handle.hover();
        await page.mouse.down();
        await dropTarget.hover();
        await dropTarget.hover();
        await page.waitForTimeout(1000);
        await page.mouse.up();

        await expect(setlistItems.nth(0)).toContainText('Another Song To Add');
        await expect(setlistItems.nth(1)).toContainText('Interlude To Add');
        await expect(setlistItems.nth(2)).toContainText('Song Title 1');
    });

    test('should reorder items with the keyboard and persist the order', async ({ page }) => {
        for (const item of [
            { item_type: 'song', item_id: 1 },
            { item_type: 'interlude', item_id: 1 },
            { item_type: 'song', item_id: 2 }
        ]) {
            const response = await page.request.post(`/api/setlist/${setlistId}/items`, { data: item });
            expect(response.ok()).toBeTruthy();
        }
        await page.reload();
        await page.waitForTimeout(1000);

        const setlistItems = getSetlistItems(page);
        await expect(setlistItems).toHaveCount(3);
        const handle = setlistItems.filter({ hasText: 'Song Title 1' }).locator('[aria-label="Glisser pour réorganiser"]');

        await handle.focus();
        await page.keyboard.press('Space');
        await expect(handle).toHaveAttribute('aria-pressed', 'true');
        await page.keyboard.press('ArrowDown');
        await expect(setlistItems.nth(1)).toContainText('Song Title 1');

        const saved = page.waitForResponse((response) => response.url().includes('?/updateOrder'));
        await page.keyboard.press('Space');
        expect((await saved).ok()).toBeTruthy();

        await page.reload();
        await expect(setlistItems).toHaveCount(3);
        await expect(setlistItems.nth(0)).toContainText('Test Interlude');
        await expect(setlistItems.nth(1)).toContainText('Song Title 1');
        await expect(setlistItems.nth(2)).toContainText('Song Title 2');
    });

    test('should navigate to new song page and back via cancel', async ({ page }) => {
        await getLibraryContainer(page).getByRole('link', { name: '+ Créer une chanson' }).click();

        await page.waitForURL(`/song/new?redirectTo=${addUrl}`);
        await expect(page.getByRole('heading', { name: 'Ajouter une chanson à votre bibliothèque' })).toBeVisible();

        await page.getByRole('link', { name: 'Annuler' }).click();

        await page.waitForURL(addUrl);
        await expect(page.getByRole('heading', { name: /Construire la setlist :/ })).toBeVisible();
    });

    test('should navigate to new interlude page and back via cancel', async ({ page }) => {
        const library = getLibraryContainer(page);

        await library.getByRole('button', { name: /Interludes \(\d+\)/ }).click();
        await library.getByRole('link', { name: '+ Créer un interlude' }).click();

        await page.waitForURL(`/interlude/new?redirectTo=${addUrl}`);
        await expect(page.getByRole('heading', { name: 'Ajouter un nouvel interlude' })).toBeVisible();

        await page.getByRole('link', { name: 'Annuler' }).click();

        await page.waitForURL(addUrl);
        await expect(page.getByRole('heading', { name: /Construire la setlist :/ })).toBeVisible();
    });
});
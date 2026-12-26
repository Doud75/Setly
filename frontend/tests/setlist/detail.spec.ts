import { test, expect, type Page } from '@playwright/test';

async function login(page: Page) {
    await page.goto('/login');
    await page.getByLabel("Nom d'utilisateur").fill('testuser');
    await page.locator('#password').fill('password123');
    await page.getByRole('button', { name: 'Se connecter', exact: true }).click();
    await page.waitForURL('/');
}

const SETLIST_ID = 1;
const SETLIST_URL = `/setlist/${SETLIST_ID}`;
const getSetlistItems = (page: Page) => page.locator('ul[data-testid="setlist-items"] > li');

const SEEDED_TITLES = ['Song Title 1', 'Song Title 2', 'Test Interlude'];

const waitForOrderSaved = (page: Page) =>
    page.waitForResponse((response) => response.url().includes('?/updateOrder'));

async function getTitles(page: Page) {
    const texts = await getSetlistItems(page).allTextContents();
    return texts.map((text) => SEEDED_TITLES.find((title) => text.includes(title)) ?? text);
}

test.describe('Setlist Detail Page', () => {

    test.beforeEach(async ({ page }) => {
        await login(page);
        await page.goto(SETLIST_URL);
        await page.waitForTimeout(1000);
    });

    test('should display the setlist items in the correct initial order', async ({ page }) => {
        const items = getSetlistItems(page);

        await expect(items).toHaveCount(3);
        await expect(items.nth(0)).toContainText('Song Title 1');
        await expect(items.nth(1)).toContainText('Test Interlude');
        await expect(items.nth(2)).toContainText('Song Title 2');
    });

    test('should reorder items using drag and drop', async ({ page }) => {
        const handle = page.locator('li').filter({ hasText: 'Song Title 1' }).locator('[aria-label="Glisser pour réorganiser"]');
        const dropTarget = page.locator('li').filter({ hasText: 'Song Title 2' });

        await handle.hover();
        await page.mouse.down();
        await dropTarget.hover();
        await dropTarget.hover();
        await page.waitForTimeout(1000);

        const saved = waitForOrderSaved(page);
        await page.mouse.up();
        expect((await saved).ok()).toBeTruthy();

        const items = getSetlistItems(page);
        await expect(items.first()).toContainText('Test Interlude');

        const reorderedItems = page.locator('ul[data-testid="setlist-items"] > li');
        await expect(reorderedItems.nth(0)).toContainText('Test Interlude');
        await expect(reorderedItems.nth(1)).toContainText('Song Title 2');
        await expect(reorderedItems.nth(2)).toContainText('Song Title 1');

        await page.reload();
        await expect.poll(() => getTitles(page)).toEqual(['Test Interlude', 'Song Title 2', 'Song Title 1']);
    });

    test('should reorder items with the keyboard and cancel with Escape', async ({ page }) => {
        const items = getSetlistItems(page);
        const announcement = page.getByTestId('reorder-announcement');
        await expect(items).toHaveCount(3);
        const initialTitles = await getTitles(page);
        const [first, second, third] = initialTitles;
        const handle = items.filter({ hasText: first }).locator('[aria-label="Glisser pour réorganiser"]');

        await expect(handle).toHaveAccessibleDescription(/Espace ou Entrée pour saisir/);
        await expect(handle).toHaveAttribute('aria-pressed', 'false');
        await handle.focus();
        await page.keyboard.press('Space');
        await expect(announcement).toContainText(`${first} saisi, position 1 sur 3`);
        await expect(handle).toHaveAttribute('aria-pressed', 'true');
        await page.keyboard.press('ArrowDown');
        await expect(announcement).toContainText(`${first} déplacé en position 2 sur 3`);

        const saved = waitForOrderSaved(page);
        await page.keyboard.press('Space');
        expect((await saved).ok()).toBeTruthy();
        await expect(handle).toHaveAttribute('aria-pressed', 'false');
        await expect(announcement).toContainText(`${first} déposé en position 2 sur 3`);
        await page.waitForTimeout(1000);
        await expect(handle).toBeFocused();

        await page.reload();
        await page.waitForTimeout(1000);
        await expect.poll(() => getTitles(page)).toEqual([second, first, third]);

        await handle.focus();
        await page.keyboard.press('Enter');
        await page.keyboard.press('ArrowDown');
        await expect(items.nth(2)).toContainText(first);
        await page.keyboard.press('Escape');
        await expect(announcement).toContainText('Déplacement annulé');
        await expect(handle).toBeFocused();
        await expect.poll(() => getTitles(page)).toEqual([second, first, third]);
    });

    test('should delete an item from the setlist', async ({ page }) => {
        const interludeItem = page.locator('li').filter({ hasText: 'Test Interlude' });

        await expect(interludeItem).toBeVisible();
        await interludeItem.getByRole('button', { name: "Supprimer l'élément" }).click({ force: true });

        await expect(interludeItem).toBeHidden();
        await expect(page.locator('ul[data-testid="setlist-items"] > li')).toHaveCount(2);
    });

    test("should edit a song's notes via the modal", async ({ page }) => {
        const songItem = page.locator('li').filter({ hasText: 'Song Title 1' });
        const newNote = 'Start with the guitar riff.';

        await songItem.getByRole('button', { name: "Modifier l'élément" }).click({ force: true });
        await expect(page.getByRole('dialog')).toBeVisible();

        const noteTextarea = page.getByRole('dialog').getByPlaceholder('Ajouter un commentaire...');
        await noteTextarea.fill(newNote);
        await page.getByRole('button', { name: 'Enregistrer la note' }).click();

        await expect(page.getByRole('dialog')).toBeHidden();
        await expect(page.getByText(newNote)).toBeVisible();
    });
});
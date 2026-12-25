import { test, expect, type Browser, type Page } from '@playwright/test';

async function signup(page: Page, username: string): Promise<void> {
    await page.goto('/signup');
    await page.getByLabel("Nom d'utilisateur").fill(username);
    await page.getByLabel('Mot de passe', { exact: true }).fill('StrongPass1!');
    await page.getByRole('button', { name: 'Créer mon compte' }).click();
    await page.waitForURL('/dashboard');
}

async function signupInNewContext(browser: Browser, username: string): Promise<Page> {
    const page = await (await browser.newContext()).newPage();
    await signup(page, username);
    return page;
}

async function createBand(page: Page, admin: string, bandName: string): Promise<void> {
    await signup(page, admin);
    await page.getByRole('button', { name: 'Créer un groupe' }).click();
    await page.locator('#band-name').fill(bandName);
    await page.getByRole('button', { name: 'Créer le groupe', exact: true }).click();
    await page.waitForURL('/');
}

/** L'admin crée son groupe, puis invite un compte existant par son nom. */
async function createBandAndInvite(page: Page, admin: string, bandName: string, guest: string): Promise<void> {
    await createBand(page, admin, bandName);
    await inviteByUsername(page, guest);
}

async function inviteByUsername(page: Page, guest: string): Promise<void> {
    await page.goto('/settings/members');
    await page.getByLabel("Nom d'utilisateur").fill(guest);
    await page.getByRole('button', { name: 'Inviter', exact: true }).click();
    await expect(page.getByRole('status').filter({ hasText: guest })).toContainText('Invitation en attente');
    await expect(pendingList(page).getByText(guest)).toBeVisible();
}

const pendingList = (page: Page) => page.getByRole('region', { name: 'Invitations en attente' });

test.describe("Invitation d'un compte existant", () => {
    test("un nom inconnu ne crée pas de compte et oriente vers le lien d'invitation", async ({ page }) => {
        const ts = Date.now();
        await createBand(page, `admin_unknown_${ts}`, `Unknown Band ${ts}`);
        await page.goto('/settings/members');
        await expect(page.locator('input[type="password"]')).toHaveCount(0);

        await page.getByLabel("Nom d'utilisateur").fill(`nobody_${ts}`);
        await page.getByRole('button', { name: 'Inviter', exact: true }).click();

        const alert = page.getByRole('alert').filter({ hasText: 'Aucun compte ne porte ce nom.' });
        await expect(alert).toContainText('« Inviter par lien »');
        await expect(page.getByRole('heading', { name: 'Inviter par lien' })).toBeVisible();
        await expect(page.getByRole('heading', { name: 'Membres (1)' })).toBeVisible();
        await expect(pendingList(page)).toBeHidden();
    });

    test('un compte sans groupe voit son invitation, l\'accepte et rejoint le groupe', async ({ page, browser }) => {
        const ts = Date.now();
        const bandName = `Accept Band ${ts}`;
        const guest = `guest_accept_${ts}`;
        const guestPage = await signupInNewContext(browser, guest);
        await createBandAndInvite(page, `admin_accept_${ts}`, bandName, guest);
        await expect(page.getByRole('heading', { name: 'Membres (1)' })).toBeVisible();

        await guestPage.goto('/dashboard');
        await expect(guestPage.getByText(`admin_accept_${ts} vous invite à rejoindre ce groupe.`)).toBeVisible();
        await guestPage.getByRole('button', { name: `Accepter l'invitation de ${bandName}` }).click();
        await guestPage.waitForURL('/');
        await expect(guestPage.getByRole('heading', { name: bandName })).toBeVisible();

        await guestPage.goto('/dashboard');
        await expect(guestPage.getByRole('heading', { name: bandName, level: 2 })).toBeVisible();
        await expect(guestPage.getByRole('button', { name: 'Groupe par défaut', exact: true })).toBeVisible();
        await expect(guestPage.getByText('Invitations reçues')).toBeHidden();

        await page.reload();
        await expect(page.getByRole('heading', { name: 'Membres (2)' })).toBeVisible();
        await expect(pendingList(page)).toBeHidden();

        await guestPage.context().close();
    });

    test('refuser ne donne aucun accès, et l\'admin peut réinviter puis annuler', async ({ page, browser }) => {
        const ts = Date.now();
        const bandName = `Decline Band ${ts}`;
        const guest = `guest_decline_${ts}`;
        const guestPage = await signupInNewContext(browser, guest);
        await createBandAndInvite(page, `admin_decline_${ts}`, bandName, guest);

        await guestPage.goto('/dashboard');
        await guestPage.getByRole('button', { name: `Refuser l'invitation de ${bandName}` }).click();
        await expect(guestPage.getByText(bandName)).toBeHidden();
        await expect(guestPage.getByText("Vous ne faites partie d'aucun groupe pour le moment.")).toBeVisible();

        await page.reload();
        await expect(page.getByRole('heading', { name: 'Membres (1)' })).toBeVisible();
        await expect(pendingList(page)).toBeHidden();

        await inviteByUsername(page, guest);
        await guestPage.reload();
        const acceptButton = guestPage.getByRole('button', { name: `Accepter l'invitation de ${bandName}` });
        await expect(acceptButton).toBeVisible();

        await page.getByRole('button', { name: `Annuler l'invitation de ${guest}` }).click();
        await expect(pendingList(page)).toBeHidden();

        await acceptButton.click();
        await expect(guestPage.getByText("Cette invitation n'est plus disponible.")).toBeVisible();
        await expect(acceptButton).toBeHidden();

        await guestPage.context().close();
    });
});

import { test, expect, type Page } from '@playwright/test';

async function login(page: Page, user: string, pass: string) {
    await page.goto('/login');
    await page.getByLabel("Nom d'utilisateur").fill(user);
    await page.locator('#password').fill(pass);
    await page.getByRole('button', { name: 'Se connecter', exact: true }).click();
    await page.waitForURL('/');
}

async function logout(page: Page) {
    await page.goto('/');
    await page.getByRole('button', { name: "Ouvrir le menu du profil" }).click();
    await page.getByRole('menuitem', { name: 'Déconnexion' }).click();
    await page.waitForURL('/login');
}

test.describe.serial('Settings - Account Page', () => {
    // On se connecte en tant que notre nouvel utilisateur dédié
    const userForTest = 'passwordChangeUser';

    test.beforeEach(async ({ page }) => {
        await login(page, userForTest, 'password123');
        await page.goto('/settings/account');
    });

    test('should display the change password form', async ({ page }) => {
        await expect(page.getByRole('heading', { name: 'Mon Compte' })).toBeVisible();
        await expect(page.getByLabel('Ancien mot de passe')).toBeVisible();
        await expect(page.getByLabel('Nouveau mot de passe', { exact: true })).toBeVisible();
        await expect(page.getByLabel('Confirmer le nouveau mot de passe')).toBeVisible();
    });

    test('should show an error for incorrect current password', async ({ page }) => {
        await page.getByLabel('Ancien mot de passe').fill('wrongpassword');
        await page.getByLabel('Nouveau mot de passe', { exact: true }).fill('newpassword123');
        await page.getByLabel('Confirmer le nouveau mot de passe').fill('newpassword123');
        await page.getByRole('button', { name: 'Sauvegarder' }).click();

        await expect(page.getByText('Votre ancien mot de passe est incorrect.')).toBeVisible();
        await expect(page).toHaveURL('/settings/account');
    });

    test('should successfully change password and allow re-login', async ({ page }) => {
        const newPassword = 'NewPassword123!';

        await page.getByLabel('Ancien mot de passe').fill('password123');
        await page.getByLabel('Nouveau mot de passe', { exact: true }).fill(newPassword);
        await page.getByLabel('Confirmer le nouveau mot de passe').fill(newPassword);
        await page.getByRole('button', { name: 'Sauvegarder' }).click();

        await page.waitForURL('/');
        await expect(page.getByRole('heading', { name: 'The Testers' })).toBeVisible();

        await logout(page);

        await page.getByLabel("Nom d'utilisateur").fill(userForTest);
        await page.locator('#password').fill('password123');
        await page.getByRole('button', { name: 'Se connecter', exact: true }).click();
        await expect(page.getByText('Identifiant ou mot de passe incorrect.')).toBeVisible();

        await page.locator('#password').fill(newPassword);
        await page.getByRole('button', { name: 'Se connecter', exact: true }).click();
        await page.waitForURL('/');
        await expect(page.getByRole('heading', { name: 'The Testers' })).toBeVisible();
    });
});

test.describe('Settings - Account Page (Orphan User)', () => {
    test('should allow an orphan user to access settings and change password', async ({ page }) => {
        const ts = Date.now();
        const username = `orphan_account_${ts}`;
        const password = 'StrongPass1!';
        const newPassword = 'NewOrphanPass1!';

        // Signup without a band — lands directly on /dashboard (orphan state)
        await page.goto('/signup');
        await page.getByLabel("Nom d'utilisateur").fill(username);
        await page.getByLabel('Mot de passe', { exact: true }).fill(password);
        await page.getByRole('button', { name: 'Créer mon compte' }).click();
        await page.waitForURL('/dashboard');

        // Settings account should be accessible without a band
        await page.goto('/settings/account');
        await expect(page.getByRole('heading', { name: 'Mon Compte' })).toBeVisible();

        // Should be able to change the password
        await page.getByLabel('Ancien mot de passe').fill(password);
        await page.getByLabel('Nouveau mot de passe', { exact: true }).fill(newPassword);
        await page.getByLabel('Confirmer le nouveau mot de passe').fill(newPassword);
        await page.getByRole('button', { name: 'Sauvegarder' }).click();

        // After password change, no active band → should end up at /dashboard
        await page.waitForURL('/dashboard');
    });
});

test.describe('Settings - Account Page (API tokens)', () => {
    test('should create a token, show it once, then revoke it', async ({ page, request }) => {
        await page.goto('/signup');
        await page.getByLabel("Nom d'utilisateur").fill(`api_token_${Date.now()}`);
        await page.getByLabel('Mot de passe', { exact: true }).fill('StrongPass1!');
        await page.getByRole('button', { name: 'Créer mon compte' }).click();
        await page.waitForURL('/dashboard');

        await page.goto('/settings/account');
        await expect(page.getByRole('heading', { name: 'Accès API' })).toBeVisible();
        await expect(page.getByText("Aucun token d'accès.")).toBeVisible();

        await page.getByLabel('Nom du token').fill('Script E2E');
        await page.getByLabel('Groupes et membres : lecture').check();
        await expect(page.getByLabel('Durée de validité')).toHaveValue('90');
        await page.getByRole('button', { name: 'Créer le token' }).click();

        const clearToken = page.getByLabel('Token en clair');
        await expect(clearToken).toHaveValue(/^setly_[A-Za-z0-9_-]{43}$/);
        const token = await clearToken.inputValue();

        // `request` n'a aucun cookie de session : seul le token authentifie l'appel.
        const callApi = () =>
            request.get('/api/user/bands', { headers: { Authorization: `Bearer ${token}` } });
        expect((await callApi()).status()).toBe(200);

        const list = page.getByRole('list', { name: "Tokens d'accès" });
        await expect(list.getByText(/Expire le \d{2}\/\d{2}\/\d{4}/)).toBeVisible();

        await page.getByLabel('Ancien mot de passe').fill('wrongpassword');
        await page.getByLabel('Nouveau mot de passe', { exact: true }).fill('NewPassword123!');
        await page.getByLabel('Confirmer le nouveau mot de passe').fill('NewPassword123!');
        await page.getByRole('button', { name: 'Sauvegarder' }).click();
        await expect(page.getByText('Votre ancien mot de passe est incorrect.')).toBeVisible();
        await expect(clearToken).toHaveValue(token);

        await page.reload();
        await expect(list.getByText('Script E2E')).toBeVisible();
        await expect(list.getByText(token.slice(0, 12))).toBeVisible();
        await expect(clearToken).toHaveCount(0);
        expect(await page.content()).not.toContain(token);

        await page.getByRole('button', { name: 'Révoquer Script E2E' }).click();
        await page.getByRole('button', { name: 'Confirmer la révocation' }).click();
        await expect(page.getByText("Aucun token d'accès.")).toBeVisible();

        expect((await callApi()).status()).toBe(401);
    });

    test('should revoke API tokens when the password changes', async ({ page, request }) => {
        await page.goto('/signup');
        await page.getByLabel("Nom d'utilisateur").fill(`api_token_pw_${Date.now()}`);
        await page.getByLabel('Mot de passe', { exact: true }).fill('StrongPass1!');
        await page.getByRole('button', { name: 'Créer mon compte' }).click();
        await page.waitForURL('/dashboard');

        await page.goto('/settings/account');
        await expect(page.getByText("Aucun token d'accès.")).toBeVisible();
        await page.getByLabel('Nom du token').fill('Script E2E');
        await page.getByLabel('Groupes et membres : lecture').check();
        await page.getByRole('button', { name: 'Créer le token' }).click();

        const clearToken = page.getByLabel('Token en clair');
        await expect(clearToken).toHaveValue(/^setly_/);
        const token = await clearToken.inputValue();
        const callApi = () =>
            request.get('/api/user/bands', { headers: { Authorization: `Bearer ${token}` } });
        expect((await callApi()).status()).toBe(200);

        await page.getByLabel('Ancien mot de passe').fill('StrongPass1!');
        await page.getByLabel('Nouveau mot de passe', { exact: true }).fill('NewPassword123!');
        await page.getByLabel('Confirmer le nouveau mot de passe').fill('NewPassword123!');
        await page.getByRole('button', { name: 'Sauvegarder' }).click();
        await page.waitForURL('/dashboard');

        expect((await callApi()).status()).toBe(401);
    });
});

test.describe('Settings - Account Page (other devices)', () => {
    const password = 'StrongPass1!';
    const newPassword = 'NewPassword123!';

    async function signup(page: Page, username: string) {
        await page.goto('/signup');
        await page.getByLabel("Nom d'utilisateur").fill(username);
        await page.getByLabel('Mot de passe', { exact: true }).fill(password);
        await page.getByRole('button', { name: 'Créer mon compte' }).click();
        await page.waitForURL('/dashboard');
    }

    async function createBand(page: Page, name: string) {
        await page.goto('/dashboard');
        await page.getByRole('button', { name: 'Créer un groupe' }).click();
        await page.locator('#band-name').fill(name);
        await page.getByRole('button', { name: 'Créer le groupe', exact: true }).click();
        await page.waitForURL('/');
        await expect(page.getByRole('heading', { name })).toBeVisible();
    }

    async function changePassword(page: Page) {
        await page.goto('/settings/account');
        await page.getByLabel('Ancien mot de passe').fill(password);
        await page.getByLabel('Nouveau mot de passe', { exact: true }).fill(newPassword);
        await page.getByLabel('Confirmer le nouveau mot de passe').fill(newPassword);
        await page.getByRole('button', { name: 'Sauvegarder' }).click();
    }

    test('should close the other sessions and keep this one', async ({ page, browser }) => {
        const ts = Date.now();
        const username = `devices_${ts}`;
        await signup(page, username);
        await createBand(page, `Default ${ts}`);
        await createBand(page, `Active ${ts}`); // actif, mais pas le groupe par défaut

        const otherDevice = await browser.newContext();
        const otherPage = await otherDevice.newPage();
        await login(otherPage, username, password);

        await changePassword(page);
        await page.waitForURL('/');
        await expect(page.getByRole('heading', { name: `Active ${ts}` })).toBeVisible();

        // Son ancien JWT, refusé par les routes du compte, ne peut plus être renouvelé.
        await otherPage.goto('/settings/account');
        await otherPage.waitForURL('/login');
        await otherDevice.close();

        // Sans son JWT, cet appareil doit renouveler sa nouvelle session.
        await page.context().clearCookies({ name: 'jwt_token' });
        await page.goto('/settings/account');
        await expect(page.getByRole('heading', { name: 'Mon Compte' })).toBeVisible();
    });

    test('should allow creating an API token right after the change', async ({ page }) => {
        await signup(page, `token_after_${Date.now()}`);
        await changePassword(page);
        await page.waitForURL('/dashboard');

        await page.goto('/settings/account');
        await page.getByLabel('Nom du token').fill('Script E2E');
        await page.getByLabel('Groupes et membres : lecture').check();
        await page.getByRole('button', { name: 'Créer le token' }).click();
        await expect(page.getByLabel('Token en clair')).toHaveValue(/^setly_/);
    });

    test('should ask to log in again when the device has no refresh token', async ({ page }) => {
        const username = `no_refresh_${Date.now()}`;
        await signup(page, username);
        await page.context().clearCookies({ name: 'refresh_token' });
        await changePassword(page);

        await page.waitForURL('/login?password=changed');
        await expect(page.getByText('Votre mot de passe a été modifié.')).toBeVisible();
        await page.getByLabel("Nom d'utilisateur").fill(username);
        await page.locator('#password').fill(newPassword);
        await page.getByRole('button', { name: 'Se connecter', exact: true }).click();
        await page.waitForURL('/dashboard');
    });
});

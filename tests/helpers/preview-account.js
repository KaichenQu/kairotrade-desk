async function mockPreviewAccount(page) {
  await page.route('**/src/lib/supabase.ts*', route => route.fulfill({
    contentType: 'application/javascript',
    body: `
      export const supabase = null;
      export const supabaseEnabled = false;
      export const authConfiguration = { configured: false, providers: { google: false, apple: false, email: false }, source: 'none' };
      export async function initializeSupabase() {}
    `,
  }));
}

module.exports = { mockPreviewAccount };

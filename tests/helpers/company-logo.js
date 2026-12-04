async function mockCompanyLogos(page, symbols) {
  await page.route('**/src/lib/companyLogos.ts*', route => route.fulfill({
    contentType: 'application/javascript',
    body: `
      export const COMPANY_LOGOS = new Set(${JSON.stringify(symbols)});
      export const companyLogoFile = ticker => COMPANY_LOGOS.has(ticker) ? 'fixture.svg' : null;
      export const hasBrandLogo = () => false;
    `,
  }));
  await page.route('**/companies/fixture.svg', route => route.fulfill({
    contentType: 'image/svg+xml',
    body: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><circle cx="16" cy="16" r="10"/></svg>',
  }));
}

module.exports = { mockCompanyLogos };

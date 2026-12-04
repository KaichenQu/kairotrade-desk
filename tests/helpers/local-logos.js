const { existsSync } = require('node:fs');
const { resolve } = require('node:path');
const { expect } = require('@playwright/test');

function bundledLogo(directory, file) {
  return existsSync(resolve(__dirname, '../../web/public', directory, file));
}

async function expectBundledLogoOrText(container, directory, file, text) {
  const image = container.locator('img');
  if (bundledLogo(directory, file)) {
    await expect(image).toHaveAttribute('src', `/${directory}/${file}`);
    await expect.poll(() => image.evaluate(node => node.complete && node.naturalWidth > 0)).toBe(true);
  } else {
    await expect(image).toHaveCount(0);
    await expect(container).toHaveText(text);
  }
}

module.exports = { bundledLogo, expectBundledLogoOrText };

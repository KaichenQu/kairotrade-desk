const { expect } = require("@playwright/test");

// Interact with the visible shared combobox and its rendered option.
async function chooseSelect(control, value) {
  await control.click();
  const option = control
    .page()
    .getByRole("option")
    .and(control.page().locator(`[data-value=${JSON.stringify(value)}]`));
  await expect(option).toBeVisible();
  await option.click();
  await expect(control.page().getByRole("listbox")).toHaveCount(0);
}
module.exports = { chooseSelect };

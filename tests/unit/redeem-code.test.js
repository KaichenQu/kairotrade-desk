const { test } = require('node:test');
const assert = require('node:assert/strict');
const { loadTs } = require('./load-ts');
const { normalizeRedeemCode, formatRedeemInput, completeRedeemCode } = loadTs(require('node:path').resolve(__dirname, '../../web/src/lib/redeem.ts'));

test('any spelling of a valid code normalises to KT-XXXX-XXXX-XXXX', () => {
  const canonical = 'KT-7GH2-K9QM-4TXE';
  for (const input of ['KT-7GH2-K9QM-4TXE', 'kt7gh2k9qm4txe', '7gh2k9qm4txe', ' 7GH2 K9QM 4TXE ', 'kt-7gh2-k9qm-4txe'])
    assert.equal(normalizeRedeemCode(input), canonical, input);
});

test('a body that starts with K and T is not mistaken for the prefix', () => {
  assert.equal(normalizeRedeemCode('KT12-3456-789A'), 'KT-KT12-3456-789A');
});

test('O reads as 0 and I, L read as 1, like the backend', () => {
  assert.equal(normalizeRedeemCode('7GH2K9QM4TXO'), 'KT-7GH2-K9QM-4TX0');
  assert.equal(normalizeRedeemCode('KT-7GH2-K9QM-4TXI'), 'KT-7GH2-K9QM-4TX1');
  assert.equal(normalizeRedeemCode('7gh2k9qm4txl'), 'KT-7GH2-K9QM-4TX1');
});

test('wrong length, U and characters outside the alphabet are rejected', () => {
  for (const input of ['', 'KT-1234', '7GH2K9QM4TX', '7GH2K9QM4TXEE', '7GH2K9QM4TXU', '7GH2K9QM4TX!'])
    assert.equal(normalizeRedeemCode(input), null, input);
});

test('typing upper-cases and drops characters outside the code alphabet', () => {
  assert.equal(formatRedeemInput('kt-7gh2 k9qm!'), 'KT-7GH2 K9QM');
});

test('auto-submit sees a code as complete only at its twelfth body character', () => {
  for (const input of ['7GH2K9QM4TXE', 'kt-7gh2-k9qm-4txe', 'KT7GH2K9QM4TXE', '7gh2 k9qm 4txe'])
    assert.equal(completeRedeemCode(input), 'KT-7GH2-K9QM-4TXE', input);
  // Typing the prefix first: ten body characters plus KT must not submit early.
  for (const input of ['KT-7GH2-K9QM', 'KT7GH2K9QM4T', 'KT-7GH2-K9QM-4TX', '7GH2K9QM4TX', '7GH2K9QM4TXEE', ''])
    assert.equal(completeRedeemCode(input), null, input);
  assert.equal(completeRedeemCode('7GH2K9QM4TXU'), null);
  assert.equal(completeRedeemCode('7GH2K9QM4TXO'), 'KT-7GH2-K9QM-4TX0');
});

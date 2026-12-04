const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');
const React = require('../../web/node_modules/react');
const { renderToStaticMarkup } = require('../../web/node_modules/react-dom/server');

const ui = file => path.resolve(__dirname, '../../web/src/components/ui', file);
const stubs = {
  'react-router-dom': { Link: ({ to, children, ...rest }) => React.createElement('a', { href: to, ...rest }, children) },
  'lucide-react': { ChevronDown: () => null },
  './Skeleton': { Skeleton: () => React.createElement('i', { className: 'skeleton' }) },
};
const h = React.createElement;
const html = element => renderToStaticMarkup(element);

test('a loading stat tile shows a skeleton and no figure; a linked tile is one link', () => {
  const { StatTile, StatTiles } = loadTs(ui('StatTile.tsx'), stubs);
  const loading = html(h(StatTile, { label: 'SPY', value: '512.30', change: '+1.20', loading: true }));
  assert.match(loading, /skeleton/);
  assert.doesNotMatch(loading, /512\.30|\+1\.20/);
  assert.match(loading, /aria-busy="true"/);
  const linked = html(h(StatTiles, { label: '指数' }, h(StatTile, { label: 'SPY', value: '—', href: '/desk' })));
  assert.match(linked, /^<div class="ui-stats" role="group" aria-label="指数"><a href="\/desk" class="ui-stat">/);
  assert.doesNotMatch(linked, /ui-stat-change/);
});

test('a list row is a link, a button or plain text, and keeps both figures', () => {
  const { ListRow } = loadTs(ui('ListRow.tsx'), stubs);
  assert.match(html(h(ListRow, { title: 'NVDA', href: '/desk', trailing: '120.00', meta: '+2.1%' })), /<li class="ui-list-row"><a href="\/desk" class="ui-list-body">.*120\.00.*\+2\.1%/);
  assert.match(html(h(ListRow, { title: 'NVDA', onClick() {} })), /<button type="button" class="ui-list-body">/);
  assert.doesNotMatch(html(h(ListRow, { title: 'NVDA' })), /<a |<button/);
});

test('inspector sections keep the caller\'s open state, and the grabber names and controls the sheet', () => {
  const { Inspector, InspectorSection } = loadTs(ui('Inspector.tsx'), stubs);
  const markup = html(h(Inspector, { label: '规则', className: 'strategy-inspector', sections: [{ id: 'a', title: '来源', defaultOpen: true, content: 'x' }, { id: 'b', title: '规则', content: 'y' }] },
    h(InspectorSection, { title: '备注' }, 'z')));
  assert.match(markup, /^<aside id="([^"]+)" class="ui-inspector strategy-inspector" aria-label="规则"><button type="button" class="ui-inspector-grabber" aria-label="规则" aria-expanded="false" aria-controls="\1">/);
  assert.deepEqual([...markup.matchAll(/<details class="ui-inspector-section"( open="")?>/g)].map(match => Boolean(match[1])), [true, false, false]);
});

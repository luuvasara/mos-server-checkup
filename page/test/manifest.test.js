import assert from 'node:assert/strict';
import fs from 'node:fs';
import test from 'node:test';
import config from '../plugin.config.js';

const read = (path) => fs.readFileSync(new URL(path, import.meta.url), 'utf8');
const source = read('../plugin.config.js');
// MOS does not run the file: it takes the first match of these in its text
// (mos-api, plugins.service.js). Without a name it refuses the install.
const asMOS = (key) => source.match(new RegExp(`${key}:\\s*['"]([^'"]+)['"]`))?.[1];

test('MOS reads the name the package has', () => {
  const name = read('../../build.sh').match(/"Package: mos-([a-z0-9-]+)\\"/)[1];
  assert.equal(asMOS('name'), name);
  assert.equal(asMOS('displayName'), JSON.parse(read(`../../plugins/${name}.json`)).name);
  const listing = JSON.parse(read(`../../plugins/${name}.json`));
  assert.equal(listing.homepage, `https://github.com/luuvasara/mos-${name}`);
  // written once, in the listing: the build adds them to the manifest
  for (const key of ['homepage', 'support', 'donate', 'author']) assert.equal(asMOS(key), undefined, key);
});

test('every field MOS takes from the text is what the file means', () => {
  for (const key of ['name', 'displayName', 'version', 'description']) {
    assert.equal(asMOS(key), config[key], key);
  }
  // Empty on purpose: MOS then keeps the hub's picture, and the Plugins page draws icon.png.
  assert.equal(config.icon, '');
  assert.equal(asMOS('icon'), undefined);
});

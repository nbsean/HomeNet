// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';

const fs = require('node:fs');
const path = require('node:path');

const PKG = path.dirname(__dirname);

const CONTRACTS = process.env.HN_CONTRACTS;
if (!path.isAbsolute(CONTRACTS)) throw Error('Expected absolute HN_CONTRACTS');

module.exports = {
  // Browser fixtures use the application's public version. A package-specific
  // run may supply QA_PACKAGE_VERSION in the stub environment.
  packageVersion: () => fs.readFileSync(process.env.HN_VERSION_FILE, 'utf8').trim(),
  PKG,
  GENERATED: path.join(process.env.HN_GENERATED_ROOT, 'homenet-web'),
  WWW: path.join(process.env.HN_GENERATED_ROOT, 'homenet-web', 'www'),
  ROOTFS: path.join(PKG, 'root'),
  TESTS: __dirname,
  CONTRACTS,
  contract(name) { return JSON.parse(fs.readFileSync(path.join(CONTRACTS, name), 'utf8')); }
};

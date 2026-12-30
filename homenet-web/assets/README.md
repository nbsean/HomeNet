# Offline Web assets

After editing the sources, run the build commands below. The Python step
writes www/app.css, www/lang-en.js and www/static.bin offline. Normal version
preparation also regenerates these three files. Keep catalog entries unique and preserve the spelling
of service IDs. The browser requests static.bin from the loader's own origin.
Startup waits for the matching data. A failed load can be retried before
login. The first English lookup
unpacks the translation values once, from the same local file. All languages
remain available offline.

The decoder is tiny-inflate 1.0.3 under MIT. Its source is index.js with the
CommonJS export removed and the original license prepended. To reproduce
inflate.min.js, use the exact Terser version pinned in this directory's
package.json. Run the example from this directory after npm ci.
No npm dependency is installed on the router.

```js
const fs = require('node:fs');
const source = fs.readFileSync('inflate.js', 'utf8');
const header = source.slice(0, source.indexOf('*/') + 2);
require('terser').minify('(function(){' + source + 'return tinf_uncompress;})()', {
  sourceMap: false, compress: false, mangle: true, format: { comments: false }
}).then(result => fs.writeFileSync('inflate.min.js',
  header + '\nconst tinf_uncompress=' + result.code + '\n'));
```

The Python builder and loader.js share the raw stream format. The loader
checks the total length and Adler-32 before decoding. This detects stale
assets but does not replace package verification. The first two DEFLATE streams
hold the service data and CSS, then the UI strings. The latter uses
a frequency table for non-ASCII UTF-16 units and expands in place.
The English dictionary uses a third stream. Test both lazy and eager dictionary loading when changing the format.

The theme and base layout remain in the blocking app.css. The rest of the
stylesheet is stored as complete CSS rules in the same compressed data bundle
and appended to the local stylesheet before rendering. Keep the base layout
before the first .topbar rule and regenerate all three assets together.

The English dictionary, decoded SVGs and grouped catalog are compared against
their source files by `node --test homenet-web/tests/lang.test.js`.

The offline QR encoder and portable YAML generator
are maintained in qr.js and client-profile.js here. lang.js
is the source of the translation runtime. Edit api.js, app.js, review.js
and page-*.js in this directory. Business code and styles use business-*.js and business-*.css. The SDK uses generated copies in www.
The offline build collects static markup and labels from the app, API
adapter and pages in markup.json. Repeated strings use local bindings.
One-use strings at the end of each list get short keys on a private table.
The data bundle reuses the dictionary index for matching labels. Each list
is keyed by the hash of the uncompressed strings. Tests that load the built
adapter in a VM use installLabels from tests/lang-keys.js to run the same
decoder before client initialization.

split-routes.cjs separates shared helpers from the route editor before
minification. Keep stateful editor code on the deferred side. Shared
declarations belong in the explicit list in that file. The API, app and
overview wait for HomeNetReady. The first visit to routes or services loads
the editor. Maintenance and onboarding load the maintenance and VPS scripts.
Inbound still loads its own page and QR helper. Every deferred URL comes
from the loader's own origin with the active version and a SHA-256 integrity
check. These scripts must be byte-identical after package staging.

Edit the HTML template here. The Python build hashes it together with the
generated scripts (including all deferred scripts), data and stylesheet, then
stamps the ID into www/index.html, lang-en.js and asset.txt. The direct
uhttpd entry checks asset.txt without caching because equal file timestamps
can produce stale 304s. LuCI fetches its index without caching and Route B
marks its index dynamically. Only static resources may be revalidated.
Always regenerate, stage and roll back the entire www/ directory together.
The installed www/ budget is 472 KiB, with a 340,000-byte first visit.
The browser needs no compressed script sidecars or executable decoder.
Run these commands from the repository root on the build host. Only the npm cache priming step needs network access. The offline build checks all 16 Web outputs against web.sha256. After intentional changes, compare two fresh builds and review the output before updating that digest. Never use real keys
in tests.

```sh
npm ci --prefix homenet-web/assets --ignore-scripts --no-audit --no-fund
export HN_CONTRACTS="$PWD/contracts" HN_VERSION_FILE="$PWD/VERSION"
export HN_FRONTEND_STATIC="$PWD/frontend/static.json" HN_STRIP_CHECKER="$PWD/scripts/ci/check-luci-strip.js"
export HN_GENERATED_ROOT="$(mktemp -d)"
python3 -B scripts/release/prepare.py --source-root "$PWD" --output-root "$HN_GENERATED_ROOT"
python3 -B scripts/release/release-version.py --check
```

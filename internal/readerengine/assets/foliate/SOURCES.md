# Foliate reader sources

The Calibreno reader incorporates [foliate-js](https://github.com/johnfactotum/foliate-js/tree/78914aef4466eb960965702401634c2cb348e9b1) at commit `78914aef4466eb960965702401634c2cb348e9b1`. John Factotum's MIT license is in `LICENSE`.

The included modules are the dependencies of `view.js` for EPUB and MOBI, including KF8 (AZW3). Calibreno removes the other format loaders, disables script execution in chapter frames, and rejects books protected by DRM. Compatibility changes replace recent JavaScript syntax and nested CSS, and use a streaming JavaScript DEFLATE decoder for EPUB files on older versions of WebKit. Standard EPUB font obfuscation remains supported.

- `vendor/zip.js` is foliate-js's upstream bundle of [zip.js 2.8.22](https://registry.npmjs.org/@zip.js/zip.js/-/zip.js-2.8.22.tgz). Its build entry is [`rollup/zip.js`](https://github.com/johnfactotum/foliate-js/blob/78914aef4466eb960965702401634c2cb348e9b1/rollup/zip.js). See `vendor/LICENSE.zip-js` for the BSD 3-Clause license and `vendor/LICENSE.sjcl` for the Stanford Javascript Crypto Library components under the BSD 2-Clause terms.
- `vendor/fflate.js` is the `esm/browser.js` source in [fflate 0.8.2](https://registry.npmjs.org/fflate/-/fflate-0.8.2.tgz), the version in foliate-js's dependency lockfile. See `vendor/LICENSE.fflate` for its MIT license.

All modules are embedded in the reader engine and loaded locally.

On the reader's custom URL scheme, chapter frames use `srcdoc` so WebKit
can access their documents for pagination. The chapter sandbox still blocks
scripts. This applies to reflowable and fixed-layout books, including SVG pages.

Calibreno's reader controls select the paginator's column count, change
writing direction before measuring a chapter, and scroll along the reading
axis. The engine reports relocation reasons so changes in layout can preserve
a source position without storing an intermediate page.

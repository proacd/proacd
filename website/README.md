# ProaCD documentation site

A static site made with [Astro Starlight](https://starlight.astro.build), in English, Spanish and Brazilian Portuguese. Every guide shows the **UI** way and the **Manifests** way side by side (tabs that remember your choice).

```bash
yarn install
yarn dev        # http://localhost:4321, with hot reload
yarn build      # static files in dist/, with search
yarn preview    # serve dist/
```

Pages live in `src/content/docs/<lang>/`, with the same file names in `en`, `es` and `pt-br`. When you change a page, change its translations too. The site is at the root of a domain by default; for another place, build with `SITE=https://example.github.io BASE=/proacd yarn build`.

// @ts-check
import starlight from '@astrojs/starlight'
import { defineConfig } from 'astro/config'

// The site is plain static files: `yarn build` writes them to dist/, which any web server or GitHub Pages can serve.
// Set SITE and BASE when it is not at the root of a domain, for example SITE=https://proacd.github.io BASE=/proacd.
const base = process.env.BASE?.replace(/\/+$/, '') || undefined

// Links in the pages are written as /en/guides/..., which Astro leaves alone: put the base in front of them.
function remarkBaseLinks() {
  const walk = (node) => {
    if ((node.type === 'link' || node.type === 'definition') && typeof node.url === 'string' && /^\/(?!\/)/.test(node.url)) {
      node.url = base + node.url
    }
    node.children?.forEach(walk)
  }
  return (tree) => base && walk(tree)
}

export default defineConfig({
  site: process.env.SITE,
  base,
  markdown: { remarkPlugins: [remarkBaseLinks] },
  integrations: [
    starlight({
      title: 'ProaCD',
      description: 'GitOps with environment promotion built in.',
      logo: { src: './src/assets/logo.png', alt: 'ProaCD' },
      favicon: '/favicon.png',
      defaultLocale: 'en',
      locales: {
        en: { label: 'English', lang: 'en' },
        es: { label: 'Español', lang: 'es' },
        'pt-br': { label: 'Português (Brasil)', lang: 'pt-BR' },
      },
      social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/proacd/proacd' }],
      sidebar: [
        {
          label: 'Getting started',
          translations: { es: 'Primeros pasos', 'pt-BR': 'Primeiros passos' },
          items: [{ autogenerate: { directory: 'getting-started' } }],
        },
        {
          label: 'Guides',
          translations: { es: 'Guías', 'pt-BR': 'Guias' },
          items: [{ autogenerate: { directory: 'guides' } }],
        },
        {
          label: 'Reference',
          translations: { es: 'Referencia', 'pt-BR': 'Referência' },
          items: [{ autogenerate: { directory: 'reference' } }],
        },
      ],
      lastUpdated: false,
    }),
  ],
})

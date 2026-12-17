// Set theme and design before the first paint, so a dark page never flashes white.
const pref = localStorage.getItem('proacd.theme')
const dark = pref === 'dark' || (pref !== 'light' && matchMedia('(prefers-color-scheme: dark)').matches)
document.documentElement.dataset.theme = dark ? 'dark' : 'light'
const design = new URLSearchParams(location.search).get('design') || localStorage.getItem('proacd.design') || 'argo'
localStorage.setItem('proacd.design', design)
if (design !== 'nautical') document.documentElement.dataset.design = design

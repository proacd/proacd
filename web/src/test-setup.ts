import '@testing-library/jest-dom/vitest'

// jsdom has no ResizeObserver, which the emoji picker uses to size its list.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
}

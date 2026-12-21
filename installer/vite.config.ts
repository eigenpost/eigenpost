import path from 'node:path'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss()],
  // The webmail's public files: its icon and the pre-paint theme script, which without preferences follows
  // the system theme.
  publicDir: '../webmail/public',
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  build: {
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            {
              // A language loads as one chunk, as in the webmail: the shared phrases and setup's together.
              // Its `common` file stays in the main bundle.
              name: (id) => {
                const match = /\/i18n\/locales\/([^/]+)\/(?!common\.json)[^/]+\.json$/.exec(id)
                return match && match[1] !== 'en' ? `locale-${match[1]}` : null
              },
            },
          ],
        },
      },
    },
  },
  server: {
    // The setup service passes its pages on from this port (EIGENPOST_DEV_ADMIN_FRONTEND), so it can't move.
    port: 5175,
    strictPort: true,
    // The hot reload socket connects straight here, as the webmail's does.
    ws: { clientPort: 5175 },
    // Vite would otherwise serve any file in the workspace, backend/ included.
    fs: { allow: ['.', '../node_modules', '../core/packages', '../webmail/public'] },
  },
})

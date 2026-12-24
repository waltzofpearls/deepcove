import adapter from '@sveltejs/adapter-static';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';
import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'vite';

export default defineConfig({
  plugins: [
    tailwindcss(),
    sveltekit({
      compilerOptions: {
        warningFilter: (warning) => !warning.filename?.includes('.svelte-kit/generated/'),
      },
      preprocess: vitePreprocess(),
      adapter: adapter({ fallback: 'index.html' }),
    }),
  ],
  // The release this UI was built for. A node embeds it, and the web node is deployed from it.
  define: {
    __DEEPCOVE_VERSION__: JSON.stringify(process.env.DEEPCOVE_VERSION || 'dev'),
  },
});

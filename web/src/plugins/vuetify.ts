import 'vuetify/styles';
import { createVuetify } from 'vuetify';
import { aliases, mdi } from 'vuetify/iconsets/mdi-svg';
import { initialTheme } from '../stores/theme';

// Light and dark theme (NF-11). SVG icons (@mdi/js) instead of an icon font: only the icons in use
// end up in the bundle.
export const vuetify = createVuetify({
  icons: { defaultSet: 'mdi', aliases, sets: { mdi } },
  theme: {
    defaultTheme: initialTheme(),
    themes: {
      // "button" is the surface of raised buttons without a color of their own (App.vue).
      light: {
        colors: {
          primary: '#1867c0',
          background: '#f8f9fa',
          surface: '#f5f5f5',
          button: '#e9f3fe',
        },
      },
      dark: { colors: { primary: '#5c9ded', button: '#212121' } },
    },
  },
  defaults: {
    VCard: { rounded: 'lg' },
    VBtn: { rounded: 'lg' },
  },
});

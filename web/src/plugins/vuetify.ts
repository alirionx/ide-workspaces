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
      // A light grey page with very light blue cards, menus, dialogs and navigation.
      light: { colors: { primary: '#1867c0', background: '#f8f9fa', surface: '#e9f3fe' } },
      dark: { colors: { primary: '#5c9ded' } },
    },
  },
  defaults: {
    VCard: { rounded: 'lg' },
    VBtn: { rounded: 'lg' },
  },
});

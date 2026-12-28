import 'vuetify/styles';
import { createVuetify } from 'vuetify';
import { aliases, mdi } from 'vuetify/iconsets/mdi-svg';
import { initialTheme } from '../stores/theme';

const field = { variant: 'outlined', rounded: 'lg', density: 'comfortable' } as const;

// Light and dark theme (NF-11). SVG icons (@mdi/js) instead of an icon font: only the icons in use
// end up in the bundle.
export const vuetify = createVuetify({
  icons: { defaultSet: 'mdi', aliases, sets: { mdi } },
  theme: {
    defaultTheme: initialTheme(),
    themes: {
      // "button" is the background of buttons without a color of their own (styles.css),
      // "nav-active" that of the current page in the navigation.
      light: {
        variables: { 'medium-emphasis-opacity': 0.7 },
        colors: {
          primary: '#1867c0',
          background: '#f5f6f8',
          surface: '#ffffff',
          button: '#e9f3fe',
          'nav-active': '#e6ebf2',
        },
      },
      dark: {
        variables: { 'medium-emphasis-opacity': 0.72 },
        colors: {
          primary: '#6cb0ff',
          'on-primary': '#04182f',
          background: '#0e0f12',
          surface: '#16181c',
          button: '#1d2b3d',
          'nav-active': '#22252b',
        },
      },
    },
  },
  defaults: {
    VCard: { rounded: 'lg' },
    VAlert: { rounded: 'lg' },
    VBtn: { rounded: 'pill' },
    VChip: { rounded: 'pill' },
    VTextField: field,
    VTextarea: field,
    VSelect: field,
    VCombobox: field,
    VAutocomplete: field,
    VSwitch: { color: 'primary' },
  },
});

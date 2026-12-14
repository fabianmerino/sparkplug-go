import i18n from "i18next";
import { initReactI18next } from "react-i18next";
import { en } from "./en";
import { es } from "./es";

export const languages = { es: "Español", en: "English" } as const;
export type Language = keyof typeof languages;

const stored = typeof localStorage !== "undefined" ? localStorage.getItem("lang") : null;
const initial: Language = stored === "en" || stored === "es" ? stored : "es";

void i18n.use(initReactI18next).init({
  resources: { es: { translation: es }, en: { translation: en } },
  lng: initial,
  fallbackLng: "es",
  interpolation: { escapeValue: false },
});

export function setLanguage(lang: Language) {
  localStorage.setItem("lang", lang);
  document.documentElement.lang = lang;
  void i18n.changeLanguage(lang);
}

export default i18n;

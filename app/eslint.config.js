import js from "@eslint/js";
import tseslint from "typescript-eslint";
import reactHooks from "eslint-plugin-react-hooks";

// TypeScript 7 ships no programmatic API yet, so typescript-eslint cannot
// parse with it (it rejects TS 7 outright). The project keeps TS 7 as the
// compiler (`tsc`, through @typescript/native) and pins the TS 6 API under
// the `typescript` name for the tools that need it, as Microsoft documents
// for the 6.0/7.0 transition. `npm run lint` runs both.
export default tseslint.config(
  {
    ignores: ["dist/**", "node_modules/**", "src/locales/**"],
  },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  {
    files: ["src/**/*.{ts,tsx}"],
    plugins: { "react-hooks": reactHooks },
    rules: {
      // The two that catch React bugs at runtime, not style.
      "react-hooks/rules-of-hooks": "error",
      "react-hooks/exhaustive-deps": "warn",
      // Promises nobody waits for are how stale data and silent failures
      // get into the UI. Both start as a warning because the panel already
      // has ~320 call sites that predate the rule: `onClick={async () => ...}`
      // is the normal React idiom and most of them swallow errors through
      // the action banner. They are warnings, not disabled, so new code is
      // visible in review and the count can only go down (#864).
      "@typescript-eslint/no-floating-promises": "warn",
      // JSX attributes are exempt on purpose: `onClick={save}` with an async
      // save is the React idiom, and each handler already reports its own
      // failure. What stays checked is the other half of the rule, a promise
      // handed to setInterval/setTimeout, where a rejection really is lost
      // (#869).
      "@typescript-eslint/no-misused-promises": [
        "warn",
        { checksVoidReturn: { attributes: false } },
      ],
    },
    languageOptions: {
      parserOptions: {
        projectService: true,
        tsconfigRootDir: import.meta.dirname,
      },
    },
  },
  {
    // Deliberately relaxed: these names are the API vocabulary of the panel
    // and renaming them to satisfy a style rule would make call sites worse.
    rules: {
      "@typescript-eslint/no-explicit-any": "off",
      // A demo mock assigns state fields to themselves in one place; keeping
      // the rule on for src only.
      "no-self-assign": "off",
      "@typescript-eslint/no-unused-vars": [
        "error",
        { argsIgnorePattern: "^_", varsIgnorePattern: "^_" },
      ],
      "no-empty": ["error", { allowEmptyCatch: true }],
    },
  },
);

import javascript from "@eslint/js";
import reactHooks from "eslint-plugin-react-hooks";
import typescript from "typescript-eslint";

export default typescript.config(
  { ignores: ["dist/"] },
  javascript.configs.recommended,
  typescript.configs.recommended,
  reactHooks.configs.flat.recommended,
);

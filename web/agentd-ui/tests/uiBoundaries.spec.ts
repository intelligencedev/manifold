import { ESLint } from "eslint";
import { expect, it } from "vitest";

const eslint = new ESLint();
it.each(["ts", "tsx", "vue"])("rejects native dialogs in %s", async (ext) => {
  const body = 'window.confirm("x"); globalThis.prompt("x"); alert("x");';
  const source =
    ext === "vue" ? `<script setup lang="ts">${body}</script>` : body;
  const [result] = await eslint.lintText(source, {
    filePath: `src/views/DialogCheck.${ext}`,
  });
  expect(result?.messages.map((m) => m.ruleId)).toEqual([
    "no-restricted-properties",
    "no-restricted-properties",
    "no-restricted-globals",
  ]);
});
it.each(["utils", "lib", "api"])("keeps Vue out of %s", async (folder) => {
  const [bad] = await eslint.lintText('import { computed } from "vue";', {
    filePath: `src/${folder}/check.ts`,
  });
  expect(bad?.messages[0]?.ruleId).toBe("no-restricted-imports");
  const [good] = await eslint.lintText(
    'import { confirmDialog } from "@/composables/dialogs";',
    { filePath: "src/views/check.ts" },
  );
  expect(good?.errorCount).toBe(0);
});

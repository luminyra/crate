import { z } from "zod";

import { i18n } from "./text.ts";

// reason is why an operator does something, for the audit log. Its messages
// follow the console's language.
export const reason = z
  .string()
  .trim()
  .min(1, { error: () => i18n.t("forms.reason") })
  .max(500, { error: () => i18n.t("forms.tooLong", { max: 500 }) });

import { z } from "zod";

import { isTerm } from "./key.ts";
import { i18n } from "./text.ts";

// Form fields hold text as typed; these schemas check it. Their messages follow
// the console's language.

// reason is why an operator does something, for the audit log.
export const reason = z
  .string()
  .trim()
  .min(1, { error: () => i18n.t("forms.reason") })
  .max(500, { error: () => i18n.t("forms.tooLong", { max: 500 }) });

// required is text that may not be blank.
export const required = z
  .string()
  .trim()
  .min(1, { error: () => i18n.t("forms.required") });

// appID is the ID of an app at ward that crate can serve: not the one that
// operators sign in to, whose backend could make anybody an operator.
export const appID = (consoleApp: string) =>
  required
    .refine((v) => isTerm(v), { error: () => i18n.t("appSettings.idBad") })
    .refine((v) => v !== consoleApp, { error: () => i18n.t("appSettings.idConsole") });

export const keyName = required.max(64, { error: () => i18n.t("forms.tooLong", { max: 64 }) });

// wardKey is a secret key of an app at ward.
export const wardKey = required.regex(/^(sk|rk)_[!-~]{1,253}$/, { error: () => i18n.t("wardKey.bad") });

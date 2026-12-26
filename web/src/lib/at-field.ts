import type { FieldPath, FieldValues, UseFormReturn } from "react-hook-form";

import { ApiError } from "./api";
import { i18n } from "./text";

// atField says at a field of a form what crate found wrong with it. crate's
// refusal of a value does not name the field, so this is for forms with one that
// only crate can judge. The form's own notice then says only that nothing was
// saved.
export async function atField<T extends FieldValues, R>(form: UseFormReturn<T, unknown, T>, name: FieldPath<T>, words: string, send: () => Promise<R>): Promise<R> {
  try {
    return await send();
  } catch (e) {
    if (!(e instanceof ApiError) || e.reason !== "CRATE_INVALID_ARGUMENT") throw e;
    form.setError(name, { message: words }, { shouldFocus: true });
    throw new ApiError(e.status, e.reason, i18n.t("errors.atField"), e.detail);
  }
}

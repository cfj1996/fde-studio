import { z } from "zod";
import { MODULE_ID_REGEX } from "./module.js";

const UNSAFE_UI_PATTERN =
  /<[a-z/!]|javascript:|vbscript:|data:text\/html|(?:^|\s)on(?:click|load|error|mouseover|mouseenter|focus|blur|change|submit|input|key[a-z]+|mouse[a-z]+|pointer[a-z]+)\s*=/i;

const safeText = z
  .string()
  .min(1)
  .refine((val) => !UNSAFE_UI_PATTERN.test(val), {
    message: "Declarative ui-spec forbids scripts, inline HTML, dangerous URIs, and event handlers",
  });

export const UiFieldOptionSchema = z.object({
  label: safeText,
  value: z.union([z.string(), z.number(), z.boolean()]),
});

export const VisibleWhenSchema = z.object({
  field: z.string().min(1),
  equals: z.union([z.string(), z.number(), z.boolean()]),
});

export const NullPolicySchema = z.enum(["block_with_alert", "allow_empty"]);
export type NullPolicy = z.infer<typeof NullPolicySchema>;

export const UiFieldSchema = z.object({
  id: z.string().min(1),
  label: safeText,
  type: z.enum(["text", "number", "radio", "select", "checkbox", "date", "oss_media"]),
  required: z.boolean().optional(),
  options: z.array(UiFieldOptionSchema).optional(),
  options_from: z.string().min(1).optional(),
  min: z.number().optional(),
  max_from: z.string().min(1).optional(),
  null_policy: NullPolicySchema.optional(),
  visible_when: VisibleWhenSchema.optional(),
});
export type UiField = z.infer<typeof UiFieldSchema>;

export const UiSpecSchema = z.object({
  spec_version: z.string().regex(/^1\.\d+\.\d+$/),
  module_id: z.string().regex(MODULE_ID_REGEX),
  targets: z.object({
    native_react: z.boolean(),
    hosted_web: z.boolean(),
    text_fallback: z.boolean(),
  }),
  views: z.object({
    input_form: z
      .object({
        component: safeText,
        title: safeText,
        fields: z.array(UiFieldSchema).min(1),
      })
      .optional(),
    approval_card: z
      .object({
        component: safeText,
        title: safeText,
        diff_fields: z.array(z.string().min(1)),
        risk_notice: safeText,
      })
      .optional(),
    result_card: z
      .object({
        component: safeText,
        title: safeText,
        truth_bindings: z.array(z.string().min(1)),
      })
      .optional(),
    text_fallback: z
      .object({
        prompt_template: safeText,
        approval_link_template: safeText,
      })
      .optional(),
  }),
});
export type UiSpec = z.infer<typeof UiSpecSchema>;

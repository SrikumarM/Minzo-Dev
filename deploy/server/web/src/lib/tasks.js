// SPDX-License-Identifier: Apache-2.0
//
// Words of the Tasks screen's delete (ADR 0029): what is left of a plugin task after one version or
// all of them go. t is an item of GET /api/tasks: versions are every imported version of its major,
// highest first, and version the one that runs. Pure: node --test loads it.

// ref is the reference a pipeline writes, such as WebhookNotify@1.
export const ref = (t) => `${t.name}@${t.version.split('.')[0]}`;

// afterOne says what runs for ref(t) once version t.version is deleted.
export function afterOne(t) {
  const next = (t.versions ?? []).find((v) => v !== t.version);
  return next ? `${ref(t)} then runs version ${next}.` : `${ref(t)} is then gone: no other version of it is imported, so pipelines that use it fail to compile.`;
}

// deletePath is the call that deletes the version, or with all every version of the task.
export const deletePath = (t, all) => `/api/tasks/${encodeURIComponent(t.id)}${all ? '' : `/versions/${encodeURIComponent(t.version)}`}`;

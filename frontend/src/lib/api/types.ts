// Short names for the shapes of the API. They come from schema.d.ts, which is
// generated from api/openapi.yaml ("npm run gen:api"): never edit it by hand.
import type { components } from "./schema";

type Schemas = components["schemas"];

export type Account = Schemas["Account"];
export type Role = Schemas["Role"];
export type Member = Schemas["Member"];
export type MemberList = Schemas["MemberList"];
export type Document = Schemas["Document"];
export type DocumentDetail = Schemas["DocumentDetail"];
export type DocumentList = Schemas["DocumentList"];
export type DocumentStatus = Schemas["DocumentStatus"];
export type Extraction = Schemas["Extraction"];
export type DownloadLink = Schemas["DownloadLink"];
export type AskResponse = Schemas["AskResponse"];
export type Citation = Schemas["Citation"];
export type RegisterRequest = Schemas["RegisterRequest"];
export type LoginRequest = Schemas["LoginRequest"];
export type AddMemberRequest = Schemas["AddMemberRequest"];

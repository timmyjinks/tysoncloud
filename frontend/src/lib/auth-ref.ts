import type { useAuth } from "@clerk/clerk-react";

export type AuthState = ReturnType<typeof useAuth>;

export const authRef: { current: AuthState | null } = { current: null };

import React, { useEffect } from "react";
import {
  Outlet,
  createFileRoute,
  useRouter,
} from "@tanstack/react-router";
import { ClerkLoaded, ClerkLoading, ClerkProvider, useAuth } from "@clerk/clerk-react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { FullPageMessage } from "@/components/full-page-message";
import { authRef } from "@/lib/auth-ref";
import { clerkAppearance } from "@/lib/clerk-appearance";
import { useRuntimeEnv } from "@/lib/env";

export const Route = createFileRoute("/_app")({
  head: () => ({ meta: [{ name: "robots", content: "noindex" }] }),
  beforeLoad: () => ({ auth: authRef.current }),
  component: AppProviders,
  pendingComponent: Loading,
  errorComponent: AppError,
});

const queryClient = new QueryClient({
  defaultOptions: {
    queries: { retry: 1, refetchOnWindowFocus: false },
  },
});

function AuthSync() {
  const auth = useAuth();
  const router = useRouter();
  authRef.current = auth;
  useEffect(() => {
    if (auth.isLoaded) void router.invalidate();
  }, [auth.isLoaded, router]);
  return null;
}

function AppProviders() {
  const { env, error } = useRuntimeEnv();
  const router = useRouter();
  if (error) return <AppError error={error} />;
  if (!env) return <Loading />;
  return (
    <ClerkErrorBoundary>
      <ClerkProvider
        publishableKey={env.clerkPublishableKey}
        signInFallbackRedirectUrl="/dashboard"
        signUpFallbackRedirectUrl="/dashboard"
        afterSignOutUrl="/"
        routerPush={(to) => router.navigate({ to: to as any, replace: false })}
        routerReplace={(to) => router.navigate({ to: to as any, replace: true })}
        appearance={clerkAppearance}
      >
        <QueryClientProvider client={queryClient}>
          <ClerkLoading>
            <Loading />
          </ClerkLoading>
          <ClerkLoaded>
            <AuthSync />
            <Outlet />
          </ClerkLoaded>
        </QueryClientProvider>
      </ClerkProvider>
    </ClerkErrorBoundary>
  );
}

function Loading() {
  return (
    <FullPageMessage>
      <p>Loading…</p>
    </FullPageMessage>
  );
}

function AppError({ error }: { error: unknown }) {
  return (
    <FullPageMessage>
      <p role="alert">
        {error instanceof Error ? error.message : "Failed to load configuration."}
      </p>
    </FullPageMessage>
  );
}

class ClerkErrorBoundary extends React.Component<
  { children: React.ReactNode },
  { error: unknown }
> {
  state = { error: null as unknown };
  static getDerivedStateFromError(error: unknown) {
    return { error };
  }
  render() {
    if (this.state.error) return <AppError error={this.state.error} />;
    return this.props.children;
  }
}

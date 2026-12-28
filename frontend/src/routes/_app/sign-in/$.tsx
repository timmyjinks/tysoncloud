import { createFileRoute } from "@tanstack/react-router";
import { SignIn } from "@clerk/clerk-react";
import { AuthLayout } from "@/components/auth-layout";
import { safeRedirectTarget } from "@/lib/safe-redirect";

export const Route = createFileRoute("/_app/sign-in/$")({
  component: SignInStepPage,
});

function SignInStepPage() {
  const { redirect } = Route.useSearch();
  return (
    <AuthLayout>
      <SignIn
        routing="path"
        path="/sign-in"
        signUpUrl="/sign-up"
        forceRedirectUrl={safeRedirectTarget(redirect)}
      />
    </AuthLayout>
  );
}

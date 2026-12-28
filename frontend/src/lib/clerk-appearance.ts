export const clerkAppearance = {
  variables: {
    colorPrimary: "#ff5555",
    colorBackground: "#0d0d0d",
    colorInputBackground: "#0d0d0d",
    colorInputText: "#eeeeee",
    colorText: "#eeeeee",
    colorTextSecondary: "#cccccc",
    colorDanger: "#ff5555",
    colorSuccess: "#a3b98a",
    colorWarning: "#e8b356",
    borderRadius: "0.375rem",
    fontFamily: "'Courier Prime', 'Courier New', monospace",
  },
  elements: {
    cardBox: {
      boxShadow: "none",
      border: "none",
    },
    card: {
      backgroundColor: "#0d0d0d",
      boxShadow: "none",
      border: "none",
    },
    footer: {
      background: "none",
    },
    badge: {
      backgroundColor: "#1c1c1c",
      color: "#cccccc",
      border: "1px solid #292929",
    },
    formFieldInput: {
      backgroundColor: "#0d0d0d",
      border: "1px solid #444444",
      "&[data-variant][data-variant]": {
        borderWidth: "1px",
        boxShadow: "none",
        outline: "none",
      },
      "&:focus": {
        borderColor: "#eeeeee",
      },
    },
    formButtonPrimary: {
      backgroundColor: "#ff5555",
      color: "#0d0d0d",
      border: "none",
      boxShadow: "none",
      "&::after": {
        display: "none",
      },
      ":hover": {
        backgroundColor: "#e64545",
      },
    },
    userButtonPopoverCard: {
      backgroundColor: "#151515",
      border: "1px solid #292929",
    },
    userButtonPopoverActionButton: {
      color: "#eeeeee",
      "&:hover": {
        backgroundColor: "#242424",
        color: "#eeeeee",
      },
      "&:focus": {
        color: "#eeeeee",
      },
    },
    userButtonPopoverActionButtonText: {
      color: "#eeeeee",
      "&:hover": {
        color: "#eeeeee",
      },
    },
    userButtonPopoverActionButtonIcon: {
      color: "#cccccc",
      "&:hover": {
        color: "#cccccc",
      },
    },
    userButtonPopoverFooter: {
      backgroundColor: "#1c1c1c",
    },
    userButtonTrigger: {
      "&:hover": {
        backgroundColor: "#242424",
      },
      "&:focus": {
        boxShadow: "none",
      },
    },
    formFieldInputShowPasswordButton: {
      color: "#cccccc",
      "&:hover": {
        backgroundColor: "#242424",
        color: "#eeeeee",
      },
    },
    avatarImageActionsUpload: {
      backgroundColor: "#ff5555",
      color: "#151515",
      "&:hover": {
        backgroundColor: "#e64545",
      },
      "&:focus": {
        backgroundColor: "#e64545",
      },
    },
    avatarImageActionsUploadInDropArea: {
      backgroundColor: "#ff5555",
      color: "#151515",
      "&:hover": {
        backgroundColor: "#e64545",
      },
    },
    avatarImageActionsDownload: {
      backgroundColor: "#1c1c1c",
      color: "#eeeeee",
      "&:hover": {
        backgroundColor: "#242424",
      },
    },
    avatarImageActionsRemove: {
      backgroundColor: "#1c1c1c",
      color: "#ff5555",
      "&:hover": {
        backgroundColor: "#242424",
      },
    },
  },
};

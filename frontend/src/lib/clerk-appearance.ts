export const clerkAppearance = {
  variables: {
    colorPrimary: "#ff4433",
    colorBackground: "#100e0b",
    colorInputBackground: "#100e0b",
    colorInputText: "#f4ede1",
    colorText: "#f4ede1",
    colorTextSecondary: "#b5ac9d",
    colorDanger: "#ff4433",
    colorSuccess: "#a3b98a",
    colorWarning: "#e8b356",
    borderRadius: "0.375rem",
    fontFamily: "ui-sans-serif, system-ui, sans-serif",
  },
  elements: {
    cardBox: {
      boxShadow: "none",
      border: "none",
    },
    card: {
      backgroundColor: "#100e0b",
      boxShadow: "none",
      border: "none",
    },
    footer: {
      background: "none",
    },
    badge: {
      backgroundColor: "#1d1913",
      color: "#b5ac9d",
      border: "1px solid #2a261f",
    },
    formFieldInput: {
      backgroundColor: "#100e0b",
      border: "1px solid #3a352b",
      "&[data-variant][data-variant]": {
        borderWidth: "1px",
        boxShadow: "none",
        outline: "none",
      },
      "&:focus": {
        borderColor: "#f4ede1",
      },
    },
    formButtonPrimary: {
      backgroundColor: "#ff4433",
      color: "#100e0b",
      border: "none",
      boxShadow: "none",
      "&::after": {
        display: "none",
      },
      ":hover": {
        backgroundColor: "#e23a2c",
      },
    },
    userButtonPopoverCard: {
      backgroundColor: "#17140f",
      border: "1px solid #2a261f",
    },
    userButtonPopoverActionButton: {
      color: "#f4ede1",
      "&:hover": {
        backgroundColor: "#242019",
        color: "#f4ede1",
      },
      "&:focus": {
        color: "#f4ede1",
      },
    },
    userButtonPopoverActionButtonText: {
      color: "#f4ede1",
      "&:hover": {
        color: "#f4ede1",
      },
    },
    userButtonPopoverActionButtonIcon: {
      color: "#b5ac9d",
      "&:hover": {
        color: "#b5ac9d",
      },
    },
    userButtonPopoverFooter: {
      backgroundColor: "#1d1913",
    },
    userButtonTrigger: {
      "&:hover": {
        backgroundColor: "#242019",
      },
      "&:focus": {
        boxShadow: "none",
      },
    },
    formFieldInputShowPasswordButton: {
      color: "#b5ac9d",
      "&:hover": {
        backgroundColor: "#242019",
        color: "#f4ede1",
      },
    },
    avatarImageActionsUpload: {
      backgroundColor: "#ff4433",
      color: "#17140f",
      "&:hover": {
        backgroundColor: "#e23a2c",
      },
      "&:focus": {
        backgroundColor: "#e23a2c",
      },
    },
    avatarImageActionsUploadInDropArea: {
      backgroundColor: "#ff4433",
      color: "#17140f",
      "&:hover": {
        backgroundColor: "#e23a2c",
      },
    },
    avatarImageActionsDownload: {
      backgroundColor: "#1d1913",
      color: "#f4ede1",
      "&:hover": {
        backgroundColor: "#242019",
      },
    },
    avatarImageActionsRemove: {
      backgroundColor: "#1d1913",
      color: "#ff4433",
      "&:hover": {
        backgroundColor: "#242019",
      },
    },
  },
};

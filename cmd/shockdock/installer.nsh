!macro customUnInstall
  ClearErrors
  ExecWait '"$INSTDIR\ShockDock.exe" --uninstall-owned-vigembus' $0
  IfErrors shockdock_vigembus_failed
  StrCmp $0 0 shockdock_vigembus_done
  StrCmp $0 3010 shockdock_vigembus_reboot shockdock_vigembus_failed

  shockdock_vigembus_reboot:
    SetRebootFlag true
    Goto shockdock_vigembus_done

  shockdock_vigembus_failed:
    SetErrorLevel 1
    MessageBox MB_OK|MB_ICONEXCLAMATION "ViGEmBus could not be removed. You can remove it from Windows Settings." /SD IDOK

  shockdock_vigembus_done:
!macroend

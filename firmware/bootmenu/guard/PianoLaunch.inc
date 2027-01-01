// SPDX-License-Identifier: BSD-2-Clause-Patent
// Told to the installer when the updater's restart (the consumed one-shot
// request) starts it, and at no other start.
#define PIANO_UPDATE_ARG L" piano.update=1"
#define PIANO_LINUX_ARGS 2048 // arm64 COMMAND_LINE_SIZE, with the NUL: the EFI stub cuts what is longer

VOID PianoRequestUpdate(BOOLEAN Update)
{
    mMenu.update = Update;
}

// ARGS with PIANO_UPDATE_ARG, or NULL without the room or the memory for it.
STATIC CHAR16 *PianoUpdateArgs(CONST CHAR16 *Args)
{
    UINTN Len = Args ? StrLen(Args) : 0;
    if (Len + ARRAY_SIZE(PIANO_UPDATE_ARG) > PIANO_LINUX_ARGS) return NULL;
    CHAR16 *Out = AllocatePool(Len * sizeof(CHAR16) + sizeof(PIANO_UPDATE_ARG));
    if (!Out) return NULL;
    if (Len) CopyMem(Out, Args, Len * sizeof(CHAR16));
    CopyMem(Out + Len, PIANO_UPDATE_ARG, sizeof(PIANO_UPDATE_ARG));
    return Out;
}

// Starts of macOS that did not get to its login, as the recovery page shows them.
BOOLEAN PianoMacosFailed(VOID)
{
    if (!PianoLegacyGuard()) {
        struct boot_guard_state st;
        boot_guard_load(mMenu.session.io, &st);
        return st.g.macos != 0;
    }
    UINT8 Raw = 0;
    INTN Apid = PianoSpmiFindPpid(PIANO_BOOTGUARD_PPID, NULL);
    return Apid >= 0 && !PianoSpmiRead8(Apid, PIANO_BOOTGUARD_OFFSET, &Raw) && Raw && piano_bootguard_ours(Raw);
}

STATIC EFI_STATUS PianoStart(EFI_HANDLE ImageHandle, UNIXNU_CONFIG *Config,
                             UNIXNU_ENTRY *Entry, UINTN Index)
{
    struct piano_session *s = &mMenu.session;
    CONST CHAR8 *Id = PianoPrevious(Entry) ? "macos" : PianoPolicyId(Entry);
    BOOLEAN Mac = bh_str_eq(Id, "macos");
    BOOLEAN Prev = Mac && (PianoPrevious(Entry) || piano_use_previous(s));
    BOOLEAN Update = mMenu.update && PianoMaintenance(Entry);
    mMenu.update = FALSE;
    BOOLEAN Paused = boot_entry_should_pause(Id, &s->guard, s->has_prev);
    UNIXNU_ENTRY *Effective = Prev ? mMenu.previous : Entry;
    if (!Effective) return EFI_NOT_FOUND;
    // The table only needs to survive the DarwinBoot call and its possible
    // pre-exit fallback. Never leave a pointer to this module after return.
    EFI_STATUS Status = EFI_SUCCESS;
    if (Effective->Type == UniXNUEntryXnu)
        Status = gBS->InstallConfigurationTable(&mInventoryGuid, &mMenu.inventory);
    BOOLEAN Published = Effective->Type == UniXNUEntryXnu && !EFI_ERROR(Status);
    if (piano_session_launch(s, Id, Prev)) UniXNULog("guard: attempt write failed");
    PianoGhWdtPing();
    CHAR16 *Args = NULL;
    UNIXNU_ENTRY Copy = *Effective;
    if (Copy.Type == UniXNUEntryLinux && Copy.ArgsFile) {
        Status = PianoLoadEntryArgs(Copy.Volume, Copy.ArgsFile, Copy.Args, &Args);
        Copy.Args = Args;
    }
    CHAR16 *Told = Update && !EFI_ERROR(Status) ? PianoUpdateArgs(Copy.Args) : NULL;
    if (Told) Copy.Args = Told;
    if (!EFI_ERROR(Status)) Status = UniXNUBootEntry(ImageHandle, Config, &Copy);
    if (Args) FreePool(Args);
    if (Told) FreePool(Told);
    // A pre-exit rejection permits immediate rollback. Re-run the complete
    // loader, including the previous entry's own DT, trust cache and initrd.
    if (Published && !PianoLegacyGuard() && Mac && !Prev && mMenu.previous && !mMenu.previous->Confirm && EFI_ERROR(Status)) {
        if (piano_session_launch(s, Id, TRUE)) UniXNULog("guard: previous attempt write failed");
        PianoGhWdtPing();
        Status = UniXNUBootEntry(ImageHandle, Config, mMenu.previous);
    }
    if (Published)
        (VOID)gBS->InstallConfigurationTable(&mInventoryGuid, NULL);
    if (Entry->Type == UniXNUEntryAction && Entry->Action == UniXNUActionExit) return Status;
    if (piano_session_returned(s, Id, (unsigned)Index, (unsigned)Config->DefaultIndex, Paused)
        == BOOT_FAIL_COLD_RESET) {
        PianoGhWdtDisarm();
        gRT->ResetSystem(EfiResetCold, EFI_SUCCESS, 0, NULL);
        PianoGhWdtArm();
    }
    Config->Entries[Index].PianoFailed = TRUE;
    UINTN Next = PianoAuto(&mMenu, Config);
    mMenu.no_auto = Next == Config->EntryCount;
    if (!mMenu.no_auto) Config->DefaultIndex = Next;
    Config->Timeout = -1;
    return Status;
}

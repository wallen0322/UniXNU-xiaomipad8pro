// SPDX-License-Identifier: BSD-2-Clause-Patent
// Only test_fp_client uses this include directory. No real device is opened.
#pragma once
#include <stddef.h>
#include <stdint.h>

typedef int32_t kern_return_t;
typedef uint32_t io_service_t, io_connect_t;
enum {
    KERN_SUCCESS, kIOReturnNotFound, kIOReturnOffline, MACH_SEND_INVALID_DEST,
    kIOReturnNoDevice, kIOReturnBadMessageID, kIOReturnBusy
};
#define IO_OBJECT_NULL 0
#define kIOMainPortDefault 0
#define mach_task_self() 1
#define IOServiceMatching(name) (name)
io_service_t IOServiceGetMatchingService(unsigned, const char *);
kern_return_t IOServiceOpen(io_service_t, unsigned, unsigned, io_connect_t *);
void IOObjectRelease(io_service_t);
void IOServiceClose(io_connect_t);
kern_return_t IOConnectCallStructMethod(io_connect_t, uint32_t, const void *, size_t, void *, size_t *);
#ifndef __APPLE__
#define clock_gettime_nsec_np(clock_id) 0ULL
#endif

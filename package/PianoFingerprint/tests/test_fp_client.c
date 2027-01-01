// SPDX-License-Identifier: BSD-2-Clause-Patent
#include "piano_fp_client.h"
#include <assert.h>
#include <stdio.h>
#include <string.h>

static unsigned opens, closes, calls;
static kern_return_t open_status, call_status;

io_service_t IOServiceGetMatchingService(unsigned port, const char *name) {
    assert(port == kIOMainPortDefault && !strcmp(name, PIANO_FP_SERVICE));
    return 7;
}
kern_return_t IOServiceOpen(io_service_t service, unsigned task, unsigned type, io_connect_t *connection) {
    assert(service == 7 && task == mach_task_self() && type == PIANO_FP_OPEN_TYPE);
    *connection = ++opens;
    return open_status;
}
void IOObjectRelease(io_service_t service) { assert(service == 7); }
void IOServiceClose(io_connect_t connection) {
    assert(connection == opens);
    ++closes;
}
kern_return_t IOConnectCallStructMethod(io_connect_t connection, uint32_t selector, const void *in, size_t in_size,
                                       void *out, size_t *out_size) {
    assert(connection == opens && (selector == PianoFpGetInfo || selector == PianoFpSendRequest));
    (void)in; (void)in_size; (void)out; (void)out_size;
    ++calls;
    return call_status;
}

int main(void) {
    PianoFpClient client = {0};
    GfTransport io = piano_fp_transport(&client);
    open_status = kIOReturnBusy;
    assert(piano_fp_open(&client) == kIOReturnBusy && !client.connection);
    open_status = KERN_SUCCESS;
    assert(piano_fp_open(&client) == KERN_SUCCESS && client.connection);
    const kern_return_t dead[] = {kIOReturnOffline, MACH_SEND_INVALID_DEST, kIOReturnNoDevice};
    for (size_t i = 0; i < sizeof(dead) / sizeof(*dead); ++i) {
        unsigned before = opens;
        call_status = kIOReturnBusy;
        assert(io.call(io.ctx, PianoFpGetInfo, NULL, 0, NULL, 0) == kIOReturnBusy);
        assert(piano_fp_open(&client) == KERN_SUCCESS && opens == before);
        unsigned sent = calls, closed = closes;
        call_status = dead[i];
        uint32_t selector = i == 1 ? PianoFpSendRequest : PianoFpGetInfo;
        assert(io.call(io.ctx, selector, NULL, 0, NULL, 0) == dead[i]);
        assert(!client.connection && closes == closed + 1 && opens == before && calls == sent + 1);
        assert(io.call(io.ctx, selector, NULL, 0, NULL, 0) == kIOReturnNoDevice);
        assert(calls == sent + 1 && opens == before);
        call_status = KERN_SUCCESS;
        assert(piano_fp_open(&client) == KERN_SUCCESS && opens == before + 1);
        assert(io.call(io.ctx, PianoFpGetInfo, NULL, 0, NULL, 0) == KERN_SUCCESS);
    }
    piano_fp_close(&client);
    puts("PASS test_fp_client");
}

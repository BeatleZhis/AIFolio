/* offline — runs a command with a system-call filter that keeps it off the
 * network. Installed in the renderer image in front of "aifolio render": the
 * filter is inherited across fork and exec and cannot be dropped by children.
 *
 * Policy: allow everything except non-UNIX sockets (Quarto keeps its local
 * IPC), io_uring networking, ptrace and process-memory access, and the
 * calls that would let a process change namespaces or load kernel code.
 * The parent pod policy follows the reference publisher's renderer sandbox. */
#include <errno.h>
#include <seccomp.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/prctl.h>
#include <unistd.h>

int main(int argc, char **argv) {
    if (argc < 2) {
        fputs("usage: offline COMMAND [ARG...]\n", stderr);
        return 64;
    }
    scmp_filter_ctx ctx = seccomp_init(SCMP_ACT_ALLOW);
    if (!ctx || prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)) return 70;
    /* socket(family): anything but AF_UNIX is refused. */
    if (seccomp_rule_add(ctx, SCMP_ACT_ERRNO(EACCES), SCMP_SYS(socket), 1,
                         SCMP_A0(SCMP_CMP_NE, 1 /* AF_UNIX */))) return 70;
    static const char *const denied[] = {
        "io_uring_setup", "io_uring_enter", "io_uring_register",
        "ptrace", "process_vm_readv", "process_vm_writev", "pidfd_getfd",
        "bpf", "unshare", "setns", "mount", "umount2", "open_by_handle_at",
        "kexec_load", "init_module", "finit_module", "delete_module",
    };
    for (size_t i = 0; i < sizeof denied / sizeof denied[0]; ++i) {
        int nr = seccomp_syscall_resolve_name(denied[i]);
        if (nr != __NR_SCMP_ERROR &&
            seccomp_rule_add(ctx, SCMP_ACT_ERRNO(EACCES), nr, 0)) return 70;
    }
    if (seccomp_load(ctx)) {
        perror("seccomp_load");
        return 70;
    }
    seccomp_release(ctx);
    /* No descriptor of the caller reaches the renderer. */
    close_range(3, ~0U, 0);
    execvp(argv[1], argv + 1);
    perror("exec");
    return 70;
}

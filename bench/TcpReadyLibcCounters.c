/* Own-child-only Linux GNU dynamic diagnostic. No payload/address logging,
 * no global preload, system tracing, signal attachment or capabilities.
 * One private 4096B counter page created exclusively by the fixture child.
 * Counters are relaxed atomic, snapshots approximate a phase boundary. */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdlib.h>
#include <sys/epoll.h>
#include <sys/mman.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

enum {
    POLL_CALLS, POLL_RECORDS, POLL_READY, EPOLL_WAITS, EPOLL_EVENTS,
    EPOLL_ADD, EPOLL_MOD, EPOLL_DEL,
    RECV_CALLS, RECV_BYTES, RECV_EOF, RECV_AGAIN, RECV_ERROR,
    SEND_CALLS, SEND_BYTES, SEND_AGAIN, SEND_ERROR, CLOCK_CALLS,
    COUNTERS
};
struct TracePage {
    uint64_t magic;
    _Atomic uint64_t data[COUNTERS];
};
_Static_assert(sizeof(struct TracePage) <= 4096, "counter page");
static struct TracePage *page;
static int (*real_poll)(struct pollfd *, nfds_t, int);
static int (*real_epoll_wait)(int, struct epoll_event *, int, int);
static int (*real_epoll_ctl)(int, int, int, struct epoll_event *);
static ssize_t (*real_recv)(int, void *, size_t, int);
static ssize_t (*real_send)(int, const void *, size_t, int);
static int (*real_clock)(clockid_t, struct timespec *);
static void add(unsigned index,uint64_t value) {
    if(page) atomic_fetch_add_explicit(&page->data[index],value,memory_order_relaxed);
}
__attribute__((constructor)) static void init(void) {
    /* Fixture sets this only for the exact owned GNU binary. Never implicitly
     * instrument unrelated user processes. Absence fails the diagnostic. */
    const char *path=getenv("PROXY_OWN_TRACE_FILE");
    if(!path || !*path) _exit(91);
    real_poll=dlsym(RTLD_NEXT,"poll");
    real_epoll_wait=dlsym(RTLD_NEXT,"epoll_wait");
    real_epoll_ctl=dlsym(RTLD_NEXT,"epoll_ctl");
    real_recv=dlsym(RTLD_NEXT,"recv");
    real_send=dlsym(RTLD_NEXT,"send");
    real_clock=dlsym(RTLD_NEXT,"clock_gettime");
    if(!real_poll||!real_epoll_wait||!real_epoll_ctl||!real_recv||!real_send||!real_clock) _exit(92);
    int fd=open(path,O_RDWR|O_CREAT|O_EXCL|O_NOFOLLOW|O_CLOEXEC,0600);
    if(fd<0) _exit(93);
    if(ftruncate(fd,4096)<0){close(fd);_exit(94);}
    void *mapped=mmap(NULL,4096,PROT_READ|PROT_WRITE,MAP_SHARED,fd,0);
    close(fd);
    if(mapped==MAP_FAILED)_exit(95);
    page=mapped;
    page->magic=UINT64_C(0x50524f5859434e54);
}
int poll(struct pollfd *fds,nfds_t count,int timeout) {
    int result=real_poll(fds,count,timeout);int error=errno;
    add(POLL_CALLS,1);add(POLL_RECORDS,count);
    if(result>0)add(POLL_READY,(uint64_t)result);
    errno=error;return result;
}
int epoll_wait(int fd,struct epoll_event *events,int cap,int timeout) {
    int result=real_epoll_wait(fd,events,cap,timeout);int error=errno;
    add(EPOLL_WAITS,1);if(result>0)add(EPOLL_EVENTS,(uint64_t)result);
    errno=error;return result;
}
int epoll_ctl(int fd,int op,int socket,struct epoll_event *event) {
    int result=real_epoll_ctl(fd,op,socket,event);int error=errno;
    if(op==EPOLL_CTL_ADD)add(EPOLL_ADD,1);
    else if(op==EPOLL_CTL_MOD)add(EPOLL_MOD,1);
    else if(op==EPOLL_CTL_DEL)add(EPOLL_DEL,1);
    errno=error;return result;
}
ssize_t recv(int fd,void *buffer,size_t size,int flags) {
    ssize_t result=real_recv(fd,buffer,size,flags);int error=errno;
    add(RECV_CALLS,1);
    if(result>0)add(RECV_BYTES,(uint64_t)result);
    else if(result==0)add(RECV_EOF,1);
    else if(error==EAGAIN||error==EWOULDBLOCK)add(RECV_AGAIN,1);
    else add(RECV_ERROR,1);
    errno=error;return result;
}
ssize_t send(int fd,const void *buffer,size_t size,int flags) {
    ssize_t result=real_send(fd,buffer,size,flags);int error=errno;
    add(SEND_CALLS,1);
    if(result>0)add(SEND_BYTES,(uint64_t)result);
    else if(result<0&&(error==EAGAIN||error==EWOULDBLOCK))add(SEND_AGAIN,1);
    else if(result<0)add(SEND_ERROR,1);
    errno=error;return result;
}
int clock_gettime(clockid_t clock,struct timespec *time) {
    int result=real_clock(clock,time);int error=errno;
    add(CLOCK_CALLS,1);errno=error;return result;
}

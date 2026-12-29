/* Diagnostic only: fixed actual loopback TCP sockets, one level-ready FD.
 * Compare poll's per-call array with kqueue persistent registration.
 * No Wang code, traffic to external peers, payload allocation or QPS claim. */
#define _DARWIN_C_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <poll.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/event.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>
enum { PAIRS = 32, RECORDS = 2 * PAIRS + 1, ITERATIONS = 30000 };
static int fds[RECORDS];
static int fd_count;
static int queues[2] = {-1,-1};
static void cleanup(void) {
    for (int j=0;j<2;j++) if (queues[j]>=0) close(queues[j]);
    for (int j=0;j<fd_count;j++) close(fds[j]);
}
static void require(int condition, const char *reason) {
    if (!condition) { fprintf(stderr,"readiness kernel fixture failed: %s errno=%d\n",reason,errno); exit(1); }
}
static uint64_t ns(clockid_t clock) {
    struct timespec t;require(clock_gettime(clock,&t)==0,"clock");
    return (uint64_t)t.tv_sec*1000000000ULL+(uint64_t)t.tv_nsec;
}
static int new_tcp(void) {
    int fd=socket(AF_INET,SOCK_STREAM,0);require(fd>=0,"socket");fds[fd_count++]=fd;return fd;
}
static int watch(const struct pollfd *p,int count,int queue_index) {
    int q=kqueue();require(q>=0,"kqueue");queues[queue_index]=q;
    struct kevent changes[RECORDS];
    for(int i=0;i<count;i++) EV_SET(&changes[i],(uintptr_t)p[i].fd,EVFILT_READ,EV_ADD|EV_ENABLE,0,0,NULL);
    require(kevent(q,changes,count,NULL,0,NULL)==0,"kqueue register");
    return q;
}
static void measure(struct pollfd *p,int count,int ready,int q,int mode,int round) {
    const struct timespec zero={0,0}; struct kevent events[RECORDS];
    uint64_t c0=ns(CLOCK_PROCESS_CPUTIME_ID), w0=ns(CLOCK_MONOTONIC);
    for(int i=0;i<ITERATIONS;i++){
        if(mode==0){
            require(poll(p,(nfds_t)count,0)==1,"poll exact ready count");
            require((p[ready].revents&POLLIN)!=0,"poll exact ready identity");
        }else{
            require(kevent(q,NULL,0,events,count,&zero)==1,"kevent exact ready count");
            require(events[0].ident==(uintptr_t)p[ready].fd&&events[0].filter==EVFILT_READ&&!(events[0].flags&(EV_ERROR|EV_EOF)),"kevent exact ready identity");
        }
    }
    uint64_t w1=ns(CLOCK_MONOTONIC), c1=ns(CLOCK_PROCESS_CPUTIME_ID);
    printf("records=%d backend=%s round=%d calls=%d cpu_ns_per_call=%.2f wall_ns_per_call=%.2f\n",count,mode==0?"poll":"kqueue",round,ITERATIONS,(double)(c1-c0)/ITERATIONS,(double)(w1-w0)/ITERATIONS);
}
int main(void) {
    atexit(cleanup);
    int listener=new_tcp();struct sockaddr_in addr={0};addr.sin_family=AF_INET;addr.sin_addr.s_addr=htonl(INADDR_LOOPBACK);
    require(bind(listener,(struct sockaddr*)&addr,sizeof(addr))==0,"loopback bind");
    require(listen(listener,4)==0,"listen");
    socklen_t n=sizeof(addr);require(getsockname(listener,(struct sockaddr*)&addr,&n)==0,"bound address");
    for(int i=0;i<PAIRS;i++){
        int client=new_tcp();require(connect(client,(struct sockaddr*)&addr,sizeof(addr))==0,"loopback connect");
        int peer=accept(listener,NULL,NULL);require(peer>=0,"accept");fds[fd_count++]=peer;
    }
    require(fd_count==RECORDS,"fixed count");unsigned char value=7;
    require(send(fds[1],&value,1,0)==1,"one byte");
    struct pollfd all[RECORDS], single;
    for(int i=0;i<RECORDS;i++) all[i]=(struct pollfd){fds[i],POLLIN,0};
    single=all[2];
    int q1=watch(&single,1,0), q65=watch(all,RECORDS,1);
    for(int i=0;i<2;i++){
        struct pollfd *p=i==0?&single:all;int count=i==0?1:RECORDS,ready=i==0?0:2,q=i==0?q1:q65;
        /* warm both kernels, then mirrored order. Same unread byte. */
        struct kevent ev;const struct timespec zero={0,0};
        for(int k=0;k<100;k++){require(poll(p,(nfds_t)count,0)==1,"warm poll");require(kevent(q,NULL,0,&ev,1,&zero)==1,"warm kqueue");}
        measure(p,count,ready,q,0,1);measure(p,count,ready,q,1,1);
        measure(p,count,ready,q,1,2);measure(p,count,ready,q,0,2);
    }
    unsigned char out=0;require(recv(fds[2],&out,1,0)==1&&out==value,"exact byte retained");
    puts("Mac kernel registration comparator exact one level-ready identity across all calls, retained byte, cleanup PASS");
    return 0;
}

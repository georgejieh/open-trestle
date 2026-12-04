import jakarta.ws.rs.GET;
import jakarta.ws.rs.POST;
import jakarta.ws.rs.Path;
import jakarta.ws.rs.PathParam;

@Path("/orders")
public class OrderResource {
    @GET
    @Path("/{id}")
    public String find(@PathParam("id") String id) {
        return id;
    }

    @Path("/export")
    @GET
    public String export() {
        return "";
    }

    @POST
    public void place() {}

    @Path("items")
    public ItemResource items() {
        return new ItemResource();
    }
}
